// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: The Pumi Authors

package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	harnessv1alpha1 "getpumi.dev/pumi/api/gen/pumi/harness/v1alpha1"
)

func TestTranslate(t *testing.T) {
	read := harnessv1alpha1.Capabilities_TOOL_KIND_READ
	edit := harnessv1alpha1.Capabilities_TOOL_KIND_EDIT
	run := harnessv1alpha1.Capabilities_TOOL_KIND_RUN_COMMANDS
	web := harnessv1alpha1.Capabilities_TOOL_KIND_WEB
	network := func(a harnessv1alpha1.Capabilities_Network_Access, hosts ...string) *harnessv1alpha1.Capabilities_Network {
		return &harnessv1alpha1.Capabilities_Network{Access: a, Hosts: hosts}
	}
	tests := []struct {
		name      string
		caps      *harnessv1alpha1.Capabilities
		wantTools []string
		wantAllow []string
		wantDeny  []string
	}{
		{
			name:      "no capabilities",
			caps:      nil,
			wantTools: []string{},
			wantAllow: []string{},
			wantDeny:  []string{"Bash", "Edit", "Glob", "Grep", "NotebookEdit", "Read", "WebFetch", "WebSearch", "Write"},
		},
		{
			name:      "read only",
			caps:      &harnessv1alpha1.Capabilities{Tools: []harnessv1alpha1.Capabilities_ToolKind{read}},
			wantTools: []string{"Glob", "Grep", "Read"},
			wantAllow: []string{"Glob", "Grep", "Read"},
			wantDeny:  []string{"Bash", "Edit", "NotebookEdit", "WebFetch", "WebSearch", "Write"},
		},
		{
			name: "edit in the write paths",
			caps: &harnessv1alpha1.Capabilities{
				Tools:      []harnessv1alpha1.Capabilities_ToolKind{read, edit},
				WritePaths: []string{"src/**", "*.go"},
			},
			wantTools: []string{"Edit", "Glob", "Grep", "NotebookEdit", "Read", "Write"},
			wantAllow: []string{"Edit(//work/space/*.go)", "Edit(//work/space/src/**)", "Glob", "Grep", "Read"},
			wantDeny:  []string{"Bash", "WebFetch", "WebSearch"},
		},
		{
			name: "commands by prefix",
			caps: &harnessv1alpha1.Capabilities{
				Tools:    []harnessv1alpha1.Capabilities_ToolKind{run},
				Commands: []string{"go test", "make"},
			},
			wantTools: []string{"Bash"},
			wantAllow: []string{"Bash(go test *)", "Bash(go test)", "Bash(make *)", "Bash(make)"},
			wantDeny:  []string{"Edit", "Glob", "Grep", "NotebookEdit", "Read", "WebFetch", "WebSearch", "Write"},
		},
		{
			// An entry that begins with assignments is translated as
			// written, so it allows exactly those assignments (decision
			// 0248); the conformance suite checks what claude then
			// allows and refuses.
			name: "commands with assignments",
			caps: &harnessv1alpha1.Capabilities{
				Tools:    []harnessv1alpha1.Capabilities_ToolKind{run},
				Commands: []string{"GOWORK=off go test", "A=1 B=2 make"},
			},
			wantTools: []string{"Bash"},
			wantAllow: []string{"Bash(A=1 B=2 make *)", "Bash(A=1 B=2 make)", "Bash(GOWORK=off go test *)", "Bash(GOWORK=off go test)"},
			wantDeny:  []string{"Edit", "Glob", "Grep", "NotebookEdit", "Read", "WebFetch", "WebSearch", "Write"},
		},
		{
			name:      "web with no network",
			caps:      &harnessv1alpha1.Capabilities{Tools: []harnessv1alpha1.Capabilities_ToolKind{web}, Network: network(harnessv1alpha1.Capabilities_Network_ACCESS_NONE)},
			wantTools: []string{},
			wantAllow: []string{},
			wantDeny:  []string{"Bash", "Edit", "Glob", "Grep", "NotebookEdit", "Read", "WebFetch", "WebSearch", "Write"},
		},
		{
			name:      "web with the gateway only",
			caps:      &harnessv1alpha1.Capabilities{Tools: []harnessv1alpha1.Capabilities_ToolKind{web}, Network: network(harnessv1alpha1.Capabilities_Network_ACCESS_GATEWAY)},
			wantTools: []string{},
			wantAllow: []string{},
			wantDeny:  []string{"Bash", "Edit", "Glob", "Grep", "NotebookEdit", "Read", "WebFetch", "WebSearch", "Write"},
		},
		{
			name:      "web with hosts",
			caps:      &harnessv1alpha1.Capabilities{Tools: []harnessv1alpha1.Capabilities_ToolKind{web}, Network: network(harnessv1alpha1.Capabilities_Network_ACCESS_HOSTS, "go.dev", "pkg.go.dev")},
			wantTools: []string{"WebFetch"},
			wantAllow: []string{"WebFetch(domain:go.dev)", "WebFetch(domain:pkg.go.dev)"},
			wantDeny:  []string{"Bash", "Edit", "Glob", "Grep", "NotebookEdit", "Read", "WebSearch", "Write"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tools, settings := Translate(tt.caps, "/work/space")
			checkTranslation(t, tools, settings, tt.wantTools, tt.wantAllow, tt.wantDeny)
		})
	}
}

func checkTranslation(t *testing.T, tools []string, settings Settings, wantTools, wantAllow, wantDeny []string) {
	t.Helper()
	if !reflect.DeepEqual(tools, wantTools) {
		t.Errorf("tools = %q, want %q", tools, wantTools)
	}
	if !reflect.DeepEqual(settings.Permissions.Allow, wantAllow) {
		t.Errorf("allow = %q, want %q", settings.Permissions.Allow, wantAllow)
	}
	if !reflect.DeepEqual(settings.Permissions.Deny, wantDeny) {
		t.Errorf("deny = %q, want %q", settings.Permissions.Deny, wantDeny)
	}
	if settings.Permissions.DefaultMode != "dontAsk" {
		t.Errorf("default mode = %q, want dontAsk", settings.Permissions.DefaultMode)
	}
	if settings.Permissions.DisableBypassPermissionsMode != "disable" {
		t.Errorf("disableBypassPermissionsMode = %q, want disable", settings.Permissions.DisableBypassPermissionsMode)
	}
}

// TestEditRulesNameTheWorkspaceItself checks that an Edit rule names the
// workspace's absolute path, which Claude Code reads from a rule that starts
// with //. A rule that starts with ./ is read from claude's current
// directory, which a Bash call such as "cd api && go test ./..." moves for
// the rest of the session, after which every edit was refused (checked on
// 2026-12-01 with Claude Code 2.1.333).
func TestEditRulesNameTheWorkspaceItself(t *testing.T) {
	caps := &harnessv1alpha1.Capabilities{
		Tools:      []harnessv1alpha1.Capabilities_ToolKind{harnessv1alpha1.Capabilities_TOOL_KIND_EDIT},
		WritePaths: []string{"api/**"},
	}
	for name, tt := range map[string]struct{ workspace, want string }{
		"an absolute workspace":    {"/tmp/ws", "Edit(//tmp/ws/api/**)"},
		"a workspace with a slash": {"/tmp/ws/", "Edit(//tmp/ws/api/**)"},
		"the root":                 {"/", "Edit(//api/**)"},
		"a relative workspace":     {"ws", "Edit(/" + filepath.Join(mustWd(t), "ws") + "/api/**)"},
	} {
		t.Run(name, func(t *testing.T) {
			_, settings := Translate(caps, tt.workspace)
			if !reflect.DeepEqual(settings.Permissions.Allow, []string{tt.want}) {
				t.Errorf("allow = %q, want %q", settings.Permissions.Allow, []string{tt.want})
			}
		})
	}
}

// TestEditRulesNameTheWorkspaceThroughALink checks that a workspace reached
// through a symbolic link gets the rules of both paths: claude joins a
// relative path to its resolved current directory and keeps an absolute path
// as written (checked on 2026-12-01 with Claude Code 2.1.332).
func TestEditRulesNameTheWorkspaceThroughALink(t *testing.T) {
	resolved := mustEval(t, t.TempDir())
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(resolved, link); err != nil {
		t.Fatal(err)
	}
	caps := &harnessv1alpha1.Capabilities{
		Tools:      []harnessv1alpha1.Capabilities_ToolKind{harnessv1alpha1.Capabilities_TOOL_KIND_EDIT},
		WritePaths: []string{"api/**"},
	}
	_, settings := Translate(caps, link)
	want := sorted([]string{"Edit(/" + link + "/api/**)", "Edit(/" + resolved + "/api/**)"})
	if !reflect.DeepEqual(settings.Permissions.Allow, want) {
		t.Errorf("allow = %q, want %q", settings.Permissions.Allow, want)
	}
}

func mustWd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}

// TestSettingsJSON checks the names of the keys that Claude Code reads.
func TestSettingsJSON(t *testing.T) {
	_, settings := Translate(&harnessv1alpha1.Capabilities{Tools: []harnessv1alpha1.Capabilities_ToolKind{harnessv1alpha1.Capabilities_TOOL_KIND_READ}}, "/work/space")
	data, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"permissions":{"defaultMode":"dontAsk","disableBypassPermissionsMode":"disable","allow":["Glob","Grep","Read"],"deny":["Bash","Edit","NotebookEdit","WebFetch","WebSearch","Write"]}}`
	if string(data) != want {
		t.Errorf("settings = %s, want %s", data, want)
	}
}
