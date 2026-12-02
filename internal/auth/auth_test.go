package auth

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// fakeKeyring is an in-memory Backend; broken makes every call fail like a
// system without Secret Service.
type fakeKeyring struct {
	m      map[string]string
	broken bool
}

func (f *fakeKeyring) Get(s, a string) (string, error) {
	if f.broken {
		return "", errors.New("dbus: no secret service")
	}
	v, ok := f.m[s+"/"+a]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (f *fakeKeyring) Set(s, a, v string) error {
	if f.broken {
		return errors.New("dbus: no secret service for " + v)
	}
	f.m[s+"/"+a] = v
	return nil
}

func (f *fakeKeyring) Delete(s, a string) error {
	if f.broken {
		return errors.New("dbus: no secret service")
	}
	if _, ok := f.m[s+"/"+a]; !ok {
		return ErrNotFound
	}
	delete(f.m, s+"/"+a)
	return nil
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestKeys(t *testing.T) {
	fk := &fakeKeyring{m: map[string]string{}}
	k := &Keys{Backend: fk, Getenv: env(nil)}
	if _, _, err := k.Get("xai"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty: %v", err)
	}
	if err := k.Set("xai", "xai-secret-1234"); err != nil {
		t.Fatal(err)
	}
	if fk.m["atlana-moons/xai"] != "xai-secret-1234" {
		t.Errorf("stored %v", fk.m)
	}
	v, src, err := k.Get("xai")
	if err != nil || v != "xai-secret-1234" || src != SourceKeychain {
		t.Fatalf("get %q %s %v", v, src, err)
	}
	if _, _, err := k.Get("anthropic"); !errors.Is(err, ErrNotFound) {
		t.Error("one account per provider")
	}
	if err := k.Delete("xai"); err != nil {
		t.Fatal(err)
	}
	if err := k.Delete("xai"); err != nil {
		t.Errorf("deleting a missing key: %v", err)
	}
}

func TestEnvFallback(t *testing.T) {
	k := &Keys{Backend: &fakeKeyring{m: map[string]string{}}, Getenv: env(map[string]string{"ANTHROPIC_API_KEY": " sk-ant-env-1234 \n"})}
	v, src, err := k.Get("anthropic")
	if err != nil || v != "sk-ant-env-1234" || src != SourceEnv {
		t.Fatalf("%q %s %v", v, src, err)
	}
	// The keychain wins over the env.
	_ = k.Set("anthropic", "sk-ant-kc-1234")
	if v, src, _ := k.Get("anthropic"); v != "sk-ant-kc-1234" || src != SourceKeychain {
		t.Errorf("%q %s", v, src)
	}
	// No keychain at all: the env still works.
	k = &Keys{Backend: &fakeKeyring{broken: true}, Getenv: env(map[string]string{"XAI_API_KEY": "xai-env-1234"})}
	if v, src, err := k.Get("xai"); err != nil || v != "xai-env-1234" || src != SourceEnv {
		t.Errorf("%q %s %v", v, src, err)
	}
}

func TestKeychainUnavailable(t *testing.T) {
	for name, k := range map[string]*Keys{
		"broken": {Backend: &fakeKeyring{broken: true}},
		"none":   {},
	} {
		t.Run(name, func(t *testing.T) {
			var pe *provider.Error
			if _, _, err := k.Get("xai"); !errors.As(err, &pe) || pe.Code != provider.CodeKeychainUnavailable {
				t.Errorf("get: %v", err)
			}
			err := k.Set("xai", "xai-secret-1234")
			if !errors.As(err, &pe) || pe.Code != provider.CodeKeychainUnavailable {
				t.Errorf("set: %v", err)
			}
			if strings.Contains(err.Error(), "xai-secret-1234") {
				t.Error("the error leaks the key")
			}
			if err := k.Delete("xai"); !errors.As(err, &pe) {
				t.Errorf("delete: %v", err)
			}
		})
	}
}

func TestRedact(t *testing.T) {
	in := "401 for sk-ant-api03-AbCdEf_12 and xai-ZZZ999abc, header Authorization: Bearer abc.def-123 and x-api-key: k-1, raw hunter22"
	got := Redact(in, "hunter22")
	for _, leak := range []string{"sk-ant-api03", "xai-ZZZ", "abc.def", "k-1", "hunter22"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q still has %q", got, leak)
		}
	}
	if Redact("plain text", "ab") != "plain text" {
		t.Error("short secrets and plain text are left alone")
	}
}

func TestLogOptions(t *testing.T) {
	var b bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&b, LogOptions()))
	log.Error("call failed", "err", errors.New("bad key xai-abcdef123"), "url", "https://api.x.ai", "body", "sk-ant-zzzz9999")
	if strings.Contains(b.String(), "xai-abcdef") || strings.Contains(b.String(), "sk-ant-zzzz") {
		t.Errorf("log leaks keys: %s", b.String())
	}
}
