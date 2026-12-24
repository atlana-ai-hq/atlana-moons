package claudecli

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/permmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// permServer is the MCP server name of moons' permission tool.
const permServer = "moons_permissions"

// permTool is how claude names it: --permission-prompt-tool takes this.
const permTool = "mcp__" + permServer + "__" + permmcp.Tool

// maxRequest bounds one permission request read from the socket.
const maxRequest = 1 << 20

// approvals listens on a private unix socket for one claude call's
// permission prompts and turns each into a PermissionRequest event.
type approvals struct {
	dir, socket string
	ln          net.Listener
	stop        chan struct{}
	wg          sync.WaitGroup
}

// startApprovals makes a 0700 folder with the socket in it. send delivers
// events; it must keep working until close returns.
func startApprovals(tempDir string, send func(provider.Event)) (*approvals, error) {
	dir, err := os.MkdirTemp(tempDir, "moons-perm-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	a := &approvals{dir: dir, socket: filepath.Join(dir, "s"), stop: make(chan struct{})}
	if a.ln, err = net.Listen("unix", a.socket); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		for {
			c, err := a.ln.Accept()
			if err != nil {
				return // closed
			}
			a.wg.Add(1)
			go func() {
				defer a.wg.Done()
				a.handle(c, send)
			}()
		}
	}()
	return a, nil
}

func (a *approvals) handle(c net.Conn, send func(provider.Event)) {
	defer c.Close()
	var r permmcp.Request
	// The request is one small JSON object: bound what we read.
	if err := json.NewDecoder(io.LimitReader(c, maxRequest)).Decode(&r); err != nil {
		return
	}
	answer := make(chan bool, 1)
	send(provider.Event{Kind: provider.EventPermissionRequest, Perm: &provider.Permission{
		Tool: r.Tool, Summary: summarize(r.Input), Done: a.stop,
		Reply: func(allow bool) {
			select {
			case answer <- allow:
			default: // answered already
			}
		},
	}})
	ans := permmcp.Answer{}
	select {
	case ans.Allow = <-answer:
	case <-a.stop:
		ans.Message = i18n.T("The reply ended before the user answered.")
	}
	_ = json.NewEncoder(c).Encode(ans)
}

// close stops listening, denies the questions still open and removes the
// socket folder.
func (a *approvals) close() {
	_ = a.ln.Close()
	close(a.stop)
	a.wg.Wait()
	_ = os.RemoveAll(a.dir)
}

// keyFields are the tool input fields that say what a tool touches; the
// approval prompt shows them first and in full.
var keyFields = []string{"file_path", "path", "command", "url", "pattern"}

// summaryBudget is how many characters of the other fields are shown.
const summaryBudget = 300

// summarize is the tool input shown in the approval prompt: the key fields
// first and never cut, then the rest as JSON, cut to summaryBudget
// characters with a note of how many were hidden.
func summarize(in json.RawMessage) string {
	var v any
	if json.Unmarshal(in, &v) != nil {
		return cut(string(in))
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return cut(plainJSON(v))
	}
	var parts []string
	for _, k := range keyFields {
		if val, ok := obj[k]; ok {
			parts = append(parts, k+"="+plainJSON(val))
			delete(obj, k)
		}
	}
	if len(obj) > 0 {
		parts = append(parts, cut(plainJSON(obj)))
	}
	return strings.Join(parts, " ")
}

// plainJSON is v as JSON a person can read: json.Marshal would write the
// &, < and > of a command as \u0026, \u003c and \u003e.
func plainJSON(v any) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// cut keeps the first summaryBudget characters of s.
func cut(s string) string {
	r := []rune(s)
	if len(r) <= summaryBudget {
		return s
	}
	return string(r[:summaryBudget]) + "… " + i18n.Sprintf("(+%d chars hidden)", len(r)-summaryBudget)
}

// withPermissionServer adds moons' permission MCP server to the call's
// servers.
func withPermissionServer(servers []provider.MCPServer, cmd []string, socket string) []provider.MCPServer {
	out := append([]provider.MCPServer(nil), servers...)
	return append(out, provider.MCPServer{
		Name: permServer, Command: cmd[0], Args: append(append([]string(nil), cmd[1:]...), "--socket", socket),
	})
}
