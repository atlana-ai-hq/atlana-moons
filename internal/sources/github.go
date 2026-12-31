// Package sources fetches moons and Atlana packs from `github:` sources
// (US-11). A source is downloaded as a tarball over HTTPS (no git needed),
// pinned to a commit and extracted into a temp folder with every entry
// checked; callers validate what they find before copying anything.
package sources

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Ref is a parsed `github:owner/repo[//path][@ref]`. A single slash after the
// repo also starts the path (github:owner/repo/path).
type Ref struct {
	Owner, Repo string
	Path        string // inside the repo, "" for its root
	Ref         string // branch, tag or commit; "" for the default branch
}

func (r Ref) String() string {
	s := "github:" + r.Owner + "/" + r.Repo
	if r.Path != "" {
		s += "//" + r.Path
	}
	if r.Ref != "" {
		s += "@" + r.Ref
	}
	return s
}

var (
	namePart = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	refPart  = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)
)

// ErrBadSource means the source string isn't a github: source.
var ErrBadSource = i18n.Sentinel("a source looks like github:owner/repo//path@ref")

// Parse reads a github: source.
func Parse(s string) (Ref, error) {
	rest, ok := strings.CutPrefix(s, "github:")
	if !ok {
		return Ref{}, ErrBadSource
	}
	var r Ref
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest, r.Ref = rest[:i], rest[i+1:]
		if r.Ref == "" || !refPart.MatchString(r.Ref) || strings.Contains(r.Ref, "..") {
			return Ref{}, ErrBadSource
		}
	}
	repo, p, _ := strings.Cut(rest, "//")
	parts := strings.SplitN(repo, "/", 3)
	if len(parts) < 2 {
		return Ref{}, ErrBadSource
	}
	r.Owner, r.Repo = parts[0], parts[1]
	if len(parts) == 3 {
		if p != "" {
			return Ref{}, ErrBadSource
		}
		p = parts[2]
	}
	if !namePart.MatchString(r.Owner) || !namePart.MatchString(r.Repo) || dots(r.Owner) || dots(r.Repo) {
		return Ref{}, ErrBadSource
	}
	p = strings.Trim(p, "/")
	if p != "" {
		clean := path.Clean(p)
		if clean != p || strings.HasPrefix(clean, "../") || clean == ".." || path.IsAbs(clean) {
			return Ref{}, ErrBadSource
		}
		r.Path = p
	}
	return r, nil
}

// dots reports whether s is "." or "..", which namePart lets through but which
// would move a URL or a path up.
func dots(s string) bool { return s == "." || s == ".." }

// Default limits for what a tarball may expand to.
const (
	DefaultMaxExtract = 512 << 20 // total decompressed bytes
	DefaultMaxEntries = 20000
)

// Fetcher downloads sources. The zero value talks to GitHub.
type Fetcher struct {
	Client *http.Client
	API    string // default https://api.github.com
	Code   string // tarballs; default https://codeload.github.com
	Token  string // GITHUB_TOKEN, sent only to the hosts above; never stored
	// Hosts the client may be redirected to; default github.com hosts.
	Hosts []string
	// MaxBytes caps the tarball; default 50 MiB.
	MaxBytes int64
	// MaxExtract caps the decompressed size of the files written, in total
	// and per file; default DefaultMaxExtract.
	MaxExtract int64
	// MaxEntries caps the entries in the tarball; default DefaultMaxEntries.
	MaxEntries int
}

// limits bound what extract may write.
type limits struct {
	bytes   int64
	entries int
}

func (f *Fetcher) limits() limits {
	l := limits{bytes: f.MaxExtract, entries: f.MaxEntries}
	if l.bytes <= 0 {
		l.bytes = DefaultMaxExtract
	}
	if l.entries <= 0 {
		l.entries = DefaultMaxEntries
	}
	return l
}

// errTooBig is returned when the tarball expands past the limits.
var errTooBig = i18n.Sentinel("the download expands to too much data (a compressed bomb?)")

// errTooMany is returned when the tarball has too many entries.
var errTooMany = i18n.Sentinel("the download has too many files")

// Fetched is a source extracted into a temp folder.
type Fetched struct {
	Ref    Ref
	Commit string // the commit the ref resolved to
	SHA256 string // of the downloaded tarball
	Root   string // the temp folder (remove it with Cleanup)
	Dir    string // Root joined with Ref.Path
	// Constellation is the catalogue name it was installed by (US-17), "" for
	// a github: source given directly.
	Constellation string
	// Catalogue is the github: source of the catalogue it came from (US-18).
	Catalogue string
}

// Cleanup removes the temp folder.
func (f *Fetched) Cleanup() { os.RemoveAll(f.Root) }

func (f *Fetcher) api() string { return strings.TrimRight(or(f.API, "https://api.github.com"), "/") }
func (f *Fetcher) code() string {
	return strings.TrimRight(or(f.Code, "https://codeload.github.com"), "/")
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (f *Fetcher) allowed(u *url.URL) bool {
	hosts := f.Hosts
	if len(hosts) == 0 {
		hosts = []string{"api.github.com", "codeload.github.com", "github.com"}
	}
	for _, h := range hosts {
		if strings.EqualFold(u.Host, h) {
			return u.Scheme == "https" || len(f.Hosts) > 0 // tests may use http
		}
	}
	return false
}

func (f *Fetcher) client() *http.Client {
	base := f.Client
	if base == nil {
		base = http.DefaultClient
	}
	c := *base
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if !f.allowed(req.URL) {
			return i18n.Errorf("refused a redirect to %s", req.URL.Host)
		}
		return nil
	}
	return &c
}

func (f *Fetcher) get(ctx context.Context, u, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "atlana-moons")
	if f.Token != "" {
		req.Header.Set("Authorization", "Bearer "+f.Token)
	}
	resp, err := f.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnprocessableEntity {
			return nil, i18n.Errorf("not found on GitHub (check the repo and ref; private repos need GITHUB_TOKEN)")
		}
		if err := f.limitError(resp, time.Now()); err != nil {
			return nil, err
		}
		return nil, i18n.Errorf("GitHub answered %s", resp.Status)
	}
	return resp, nil
}

// limitError explains a refusal caused by GitHub's request limit, and nil for
// any other. GitHub answers 403 or 429 for it, and a plain 403 means something
// else, so the headers decide.
func (f *Fetcher) limitError(resp *http.Response, now time.Time) error {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return nil
	}
	used := resp.Header.Get("X-RateLimit-Remaining") == "0"
	var wait time.Duration
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
		wait = time.Duration(s) * time.Second
	} else if s, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); used && err == nil {
		wait = time.Unix(s, 0).Sub(now)
	} else if !used && resp.StatusCode != http.StatusTooManyRequests {
		return nil
	}
	// GitHub's limits reset within an hour: don't repeat a wait that makes no sense.
	minutes := int((wait + time.Minute - 1) / time.Minute)
	known := wait > 0 && wait <= 2*time.Hour
	switch {
	case known && used && f.Token == "":
		return i18n.Errorf("GitHub's hourly limit for requests without a token is used up on this network; try again in %d min, or set GITHUB_TOKEN to raise it", minutes)
	case known:
		return i18n.Errorf("GitHub is limiting requests; try again in %d min", minutes)
	case used && f.Token == "":
		return i18n.New("GitHub's hourly limit for requests without a token is used up on this network; try again later, or set GITHUB_TOKEN to raise it")
	}
	return i18n.New("GitHub is limiting requests; try again later")
}

var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Resolve turns the ref (or the default branch) into a commit SHA.
func (f *Fetcher) Resolve(ctx context.Context, r Ref) (string, error) {
	ref := r.Ref
	if ref == "" {
		ref = "HEAD"
	}
	u := fmt.Sprintf("%s/repos/%s/%s/commits/%s", f.api(), url.PathEscape(r.Owner), url.PathEscape(r.Repo), url.PathEscape(ref))
	resp, err := f.get(ctx, u, "application/vnd.github.sha")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(string(b))
	if !shaPattern.MatchString(sha) {
		return "", i18n.Errorf("GitHub didn't return a commit for %s", r.String())
	}
	return sha, nil
}

// Fetch resolves the ref, downloads the tarball of that commit and
// extracts it into a new temp folder.
func (f *Fetcher) Fetch(ctx context.Context, r Ref) (*Fetched, error) {
	sha, err := f.Resolve(ctx, r)
	if err != nil {
		return nil, err
	}
	u := fmt.Sprintf("%s/%s/%s/tar.gz/%s", f.code(), url.PathEscape(r.Owner), url.PathEscape(r.Repo), sha)
	resp, err := f.get(ctx, u, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	root, err := os.MkdirTemp("", "moons-source-*")
	if err != nil {
		return nil, err
	}
	max := f.MaxBytes
	if max <= 0 {
		max = 50 << 20
	}
	h := sha256.New()
	body := io.TeeReader(&limited{r: resp.Body, n: max}, h)
	if err := extract(body, root, r.Path, f.limits()); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	if _, err := io.Copy(io.Discard, body); err != nil { // hash the whole download
		os.RemoveAll(root)
		return nil, err
	}
	out := &Fetched{Ref: r, Commit: sha, SHA256: hex.EncodeToString(h.Sum(nil)), Root: root, Dir: root}
	if r.Path != "" {
		out.Dir = filepath.Join(root, filepath.FromSlash(r.Path))
		if fi, err := os.Stat(out.Dir); err != nil || !fi.IsDir() {
			os.RemoveAll(root)
			return nil, i18n.Errorf("%s has no folder %s", r.Owner+"/"+r.Repo, r.Path)
		}
	}
	return out, nil
}

// limited fails once more than n bytes were read.
type limited struct {
	r io.Reader
	n int64
}

func (l *limited) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, i18n.New("the download is too big")
	}
	if int64(len(p)) > l.n {
		p = p[:l.n+1]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	if l.n < 0 {
		return n, i18n.New("the download is too big")
	}
	return n, err
}

// chargeSkipped counts a skipped regular entry's size against the extract
// budget: tar.Reader decompresses it to skip it.
func chargeSkipped(h *tar.Header, budget *int64) error {
	if h.Typeflag != tar.TypeReg {
		return nil
	}
	if h.Size < 0 || h.Size > *budget {
		return errTooBig
	}
	*budget -= h.Size
	return nil
}

// extract writes the part of a GitHub tarball under only ("" for all) into
// dir, dropping the top folder (<repo>-<sha>/). Inside that part only regular
// files and folders are allowed: links and special files are refused. Paths
// that are absolute or leave dir are refused anywhere in the tarball. The
// decompressed bytes written and the number of entries are bounded by lim.
func extract(r io.Reader, dir, only string, lim limits) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return i18n.Errorf("the download isn't a tarball: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	budget, entries := lim.bytes, 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return i18n.Errorf("the download isn't a tarball: %v", err)
		}
		if entries++; entries > lim.entries {
			return errTooMany
		}
		name := filepath.ToSlash(h.Name)
		if h.Typeflag == tar.TypeXGlobalHeader || h.Typeflag == tar.TypeXHeader {
			continue
		}
		if path.IsAbs(name) || strings.Contains(name, "\\") {
			return i18n.Errorf("refused an unsafe path in the download: %s", h.Name)
		}
		_, rel, _ := strings.Cut(name, "/") // drop <repo>-<sha>/
		if rel == "" {
			if err := chargeSkipped(h, &budget); err != nil {
				return err
			}
			continue
		}
		clean := path.Clean(rel)
		if clean == ".." || strings.HasPrefix(clean, "../") {
			return i18n.Errorf("refused an unsafe path in the download: %s", h.Name)
		}
		if only != "" && clean != only && !strings.HasPrefix(clean, only+"/") {
			// Outside the folder asked for: not written, but the reader
			// still inflates it, so it counts against the budget.
			if err := chargeSkipped(h, &budget); err != nil {
				return err
			}
			continue
		}
		target := filepath.Join(dir, filepath.FromSlash(clean))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if h.Size < 0 || h.Size > budget {
				return errTooBig
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755 // keep scripts runnable
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			n, err := io.CopyN(out, tr, h.Size)
			budget -= n
			if err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		default:
			return i18n.Errorf("refused a link or special file in the download: %s", h.Name)
		}
	}
}
