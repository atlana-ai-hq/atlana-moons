package worktree

import (
	"slices"
	"strings"
)

// reads are the Git commands this package uses that change nothing. Whatever
// isn't here, or isn't recognised, counts as a write, so a new one can't
// forget Guard.
var reads = []string{"diff", "log", "ls-files", "merge-base", "rev-list", "rev-parse", "show-ref", "status", "symbolic-ref", "version"}

// writes reports whether Guard must allow this Git command.
func writes(args []string) bool {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") { // options before the command
		if args[0] == "-c" && len(args) > 1 {
			args = args[1:]
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return true
	}
	second := ""
	if len(args) > 1 {
		second = args[1]
	}
	switch args[0] {
	case "worktree":
		return second != "list"
	case "remote":
		return second != "get-url"
	case "branch":
		return second != "-r"
	case "merge": // stopping our own merge puts the checkout back as it was
		return second != "--abort"
	}
	return !slices.Contains(reads, args[0])
}
