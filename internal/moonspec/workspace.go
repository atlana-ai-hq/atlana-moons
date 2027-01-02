package moonspec

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec/schema"
)

// WorkspaceFile is the name of a workspace's file (US-54, ADR 0013).
const WorkspaceFile = "moons-workspace.yaml"

// Codes of a workspace file that can't be used.
const (
	CodeWorkspaceMissing = "workspace_missing"
	CodeWorkspaceInvalid = "workspace_invalid"
)

// Workspace is a moons-workspace.yaml: the repositories a person lists. Only
// the `moons workspace` commands read it.
type Workspace struct {
	APIVersion string                      `yaml:"apiVersion" json:"apiVersion"`
	Kind       string                      `yaml:"kind" json:"kind"`
	ID         string                      `yaml:"id" json:"id"`
	Projects   map[string]WorkspaceProject `yaml:"projects" json:"projects"`
}

// WorkspaceProject is one repository. Its paths are relative to the workspace.
type WorkspaceProject struct {
	Path   string `yaml:"path" json:"path"`
	Remote string `yaml:"remote" json:"remote,omitempty"`
	Plan   string `yaml:"plan" json:"plan,omitempty"`
}

var workspaceSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema.Workspace))
	if err != nil {
		return nil, err
	}
	if err := c.AddResource("workspace.schema.json", doc); err != nil {
		return nil, err
	}
	return c.Compile("workspace.schema.json")
})

const maxWorkspaceFile = 256 << 10

// LoadWorkspace reads and checks the workspace file in dir. It looks at no
// other file: internal/workspace checks the folders.
func LoadWorkspace(dir string) (*Workspace, []Issue) {
	file := filepath.Join(dir, WorkspaceFile)
	fi, err := os.Lstat(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, []Issue{{File: file, Code: CodeWorkspaceMissing, Message: i18n.T("there is no workspace file here")}}
	case err != nil:
		return nil, []Issue{{File: file, Code: CodeWorkspaceInvalid, Message: i18n.Sprintf("can't read: %v", err)}}
	case !fi.Mode().IsRegular() || fi.Size() > maxWorkspaceFile:
		return nil, []Issue{{File: file, Code: CodeWorkspaceInvalid, Message: i18n.T("the workspace file must be a plain file of at most 256 KiB")}}
	}
	sch, err := workspaceSchema()
	if err != nil {
		return nil, []Issue{{File: file, Code: CodeWorkspaceInvalid, Message: err.Error()}}
	}
	res := &Result{}
	var w Workspace
	if !decode(file, sch, &w, res) {
		for i := range res.Issues {
			res.Issues[i].Code = CodeWorkspaceInvalid
		}
		return nil, res.Issues
	}
	return &w, nil
}
