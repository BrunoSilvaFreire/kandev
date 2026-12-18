package securityutil

import "testing"

func TestDetectGitHookBypass(t *testing.T) {
	t.Parallel()

	execTool := "bash"
	cases := []struct {
		name       string
		actionType string
		title      string
		toolName   *string
		details    map[string]any
		wantMatch  bool
		wantFlag   string
	}{
		{
			name:       "acp execute command with --no-verify",
			actionType: "execute",
			title:      "Run git commit --no-verify -m x",
			details: map[string]any{
				"raw_input": map[string]any{"command": "git commit --no-verify -m x"},
			},
			wantMatch: true,
			wantFlag:  GitHookBypassFlagNoVerify,
		},
		{
			name:       "codex command slice with --no-gpg-sign",
			actionType: "command",
			title:      "Run command",
			details: map[string]any{
				"command": []string{"git", "commit", "--no-gpg-sign", "-m", "done"},
			},
			wantMatch: true,
			wantFlag:  GitHookBypassFlagNoGPGSign,
		},
		{
			name:       "chained shell wrapper with -C and --no-verify",
			actionType: "execute",
			toolName:   &execTool,
			details: map[string]any{
				"command": `bash -lc "cd repo && git -C . commit --no-verify -m 'msg'"`,
			},
			wantMatch: true,
			wantFlag:  GitHookBypassFlagNoVerify,
		},
		{
			name:       "quoted commit message mentioning --no-verify is allowed",
			actionType: "command",
			details: map[string]any{
				"command": `git commit -m "document --no-verify refusal"`,
			},
			wantMatch: false,
		},
		{
			name:       "normal git commit is allowed",
			actionType: "command",
			details: map[string]any{
				"command": "git commit -m 'feat: normal commit'",
			},
			wantMatch: false,
		},
		{
			name:       "git push -n dry-run is allowed",
			actionType: "command",
			details: map[string]any{
				"command": "git push -n origin main",
			},
			wantMatch: false,
		},
		{
			name:       "file write mentioning --no-verify is ignored",
			actionType: "file_write",
			title:      "Write git commit --no-verify to docs",
			details: map[string]any{
				"path": "/tmp/notes.md",
			},
			wantMatch: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flag, cmd, matched := DetectGitHookBypass(tc.actionType, tc.title, tc.toolName, tc.details)
			if matched != tc.wantMatch {
				t.Fatalf("matched = %v, want %v (flag=%q cmd=%q)", matched, tc.wantMatch, flag, cmd)
			}
			if tc.wantMatch {
				if flag != tc.wantFlag {
					t.Fatalf("flag = %q, want %q", flag, tc.wantFlag)
				}
				if cmd == "" {
					t.Fatal("expected non-empty extracted command")
				}
			}
		})
	}
}
