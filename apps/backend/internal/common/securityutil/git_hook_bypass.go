package securityutil

import (
	"slices"
	"strings"
)

const (
	// GitHookBypassFlagNoVerify is the git hook-bypass flag refused by A5.
	GitHookBypassFlagNoVerify = "--no-verify"
	// GitHookBypassFlagNoGPGSign is the git commit-signing bypass flag refused by A5.
	GitHookBypassFlagNoGPGSign = "--no-gpg-sign"
)

var shellPermissionKinds = map[string]struct{}{
	permissionTypeCommand: {},
	"execute":             {},
	"bash":                {},
	"shell":               {},
	"run":                 {},
}

var gitMutationSubcommands = map[string]struct{}{
	"commit":      {},
	"push":        {},
	"merge":       {},
	"rebase":      {},
	"cherry-pick": {},
	"revert":      {},
	"am":          {},
	"tag":         {},
	"notes":       {},
}

var gitGlobalValueOptions = map[string]struct{}{
	"-c":             {},
	"-C":             {},
	"--git-dir":      {},
	"--work-tree":    {},
	"--namespace":    {},
	"--exec-path":    {},
	"--super-prefix": {},
	"--config-env":   {},
}

// DetectGitHookBypass inspects a permission request and reports whether it is an
// agent-issued shell command performing a git mutation with --no-verify or
// --no-gpg-sign. It returns the offending flag and the extracted command text.
func DetectGitHookBypass(actionType, title string, toolName *string, details map[string]any) (flag, command string, matched bool) {
	if !isShellPermissionRequest(actionType, toolName, details) {
		return "", "", false
	}
	for _, candidate := range permissionCommandCandidates(title, details) {
		if detectedFlag, ok := detectGitHookBypassInCommand(candidate); ok {
			return detectedFlag, strings.TrimSpace(candidate), true
		}
	}
	return "", "", false
}

func isShellPermissionRequest(actionType string, toolName *string, details map[string]any) bool {
	normalizedAction := strings.ToLower(strings.TrimSpace(actionType))
	if normalizedAction != "" {
		_, ok := shellPermissionKinds[normalizedAction]
		return ok
	}
	if toolName != nil {
		if _, ok := shellPermissionKinds[strings.ToLower(strings.TrimSpace(*toolName))]; ok {
			return true
		}
	}
	return hasPermissionCommandDetail(details)
}

func hasPermissionCommandDetail(details map[string]any) bool {
	if details == nil {
		return false
	}
	if rawInput, _ := details["raw_input"].(map[string]any); rawInput != nil {
		if firstString(rawInput, "command", "cmd") != "" {
			return true
		}
	}
	return firstString(details, "command", "cmd") != ""
}

func permissionCommandCandidates(title string, details map[string]any) []string {
	candidates := make([]string, 0, 4)
	if details != nil {
		if rawInput, _ := details["raw_input"].(map[string]any); rawInput != nil {
			if cmd := firstString(rawInput, "command", "cmd"); cmd != "" {
				candidates = append(candidates, cmd)
			}
		}
		if cmd := firstString(details, "command", "cmd"); cmd != "" {
			candidates = append(candidates, cmd)
		}
		if desc := firstString(details, "description"); desc != "" {
			candidates = append(candidates, desc)
		}
	}
	if trimmed := strings.TrimSpace(title); trimmed != "" {
		candidates = append(candidates, trimmed)
	}
	return candidates
}

func detectGitHookBypassInCommand(command string) (string, bool) {
	return detectGitHookBypassTokens(tokenizeShellCommand(command), 0)
}

func detectGitHookBypassTokens(tokens []shellToken, depth int) (string, bool) {
	if depth > 4 || len(tokens) == 0 {
		return "", false
	}
	for _, segment := range splitShellSegments(tokens) {
		if flag, ok := inspectShellSegment(segment, depth); ok {
			return flag, true
		}
	}
	return "", false
}

func inspectShellSegment(segment []shellToken, depth int) (string, bool) {
	i := 0
	for i < len(segment) && isEnvAssignmentToken(segment[i]) {
		i++
	}
	if i >= len(segment) {
		return "", false
	}
	cmd := segment[i].value
	if cmd == "env" {
		i++
		for i < len(segment) && (strings.HasPrefix(segment[i].value, "-") || isEnvAssignmentToken(segment[i])) {
			i++
		}
		if i >= len(segment) {
			return "", false
		}
		cmd = segment[i].value
	}
	if isShellWrapperCommand(cmd) {
		for j := i + 1; j+1 < len(segment); j++ {
			if isShellCommandFlag(segment[j].value) {
				if flag, ok := detectGitHookBypassTokens(tokenizeShellCommand(segment[j+1].value), depth+1); ok {
					return flag, true
				}
			}
		}
	}
	if !isGitCommandToken(cmd) {
		return "", false
	}
	return inspectGitMutationTokens(segment[i+1:])
}

func inspectGitMutationTokens(args []shellToken) (string, bool) {
	subcmd := ""
	i := 0
	for i < len(args) {
		tok := args[i]
		if !tok.quoted && tok.value == "--" {
			i++
			break
		}
		if subcmd == "" {
			if strings.HasPrefix(tok.value, "-") {
				if _, takesVal := gitGlobalValueOptions[tok.value]; takesVal {
					i += 2
					continue
				}
				i++
				continue
			}
			subcmd = tok.value
			i++
			continue
		}
		i++
	}
	if _, isMutation := gitMutationSubcommands[subcmd]; !isMutation {
		return "", false
	}
	for _, tok := range args {
		if tok.quoted {
			continue
		}
		if tok.value == GitHookBypassFlagNoVerify {
			return GitHookBypassFlagNoVerify, true
		}
		if tok.value == GitHookBypassFlagNoGPGSign {
			return GitHookBypassFlagNoGPGSign, true
		}
	}
	return "", false
}

type shellToken struct {
	value  string
	quoted bool
	sep    bool
}

func tokenizeShellCommand(input string) []shellToken {
	var tokens []shellToken
	var cur strings.Builder
	var quote byte
	inToken := false
	wasQuoted := false
	flush := func() {
		if inToken {
			tokens = append(tokens, shellToken{value: cur.String(), quoted: wasQuoted})
			cur.Reset()
			inToken = false
			wasQuoted = false
		}
	}
	for i := 0; i < len(input); i++ {
		ch := input[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(input) {
				i++
				cur.WriteByte(input[i])
				continue
			}
			if ch == quote {
				quote = 0
				continue
			}
			cur.WriteByte(ch)
			continue
		}
		switch ch {
		case ' ', '\t', '\r':
			flush()
		case '\n', ';':
			flush()
			tokens = append(tokens, shellToken{sep: true})
		case '&', '|':
			flush()
			if i+1 < len(input) && input[i+1] == ch {
				i++
			}
			tokens = append(tokens, shellToken{sep: true})
		case '\'', '"':
			quote = ch
			inToken = true
			wasQuoted = true
		case '\\':
			inToken = true
			if i+1 < len(input) {
				i++
				cur.WriteByte(input[i])
			}
		default:
			inToken = true
			cur.WriteByte(ch)
		}
	}
	flush()
	return tokens
}

func splitShellSegments(tokens []shellToken) [][]shellToken {
	var segments [][]shellToken
	start := 0
	for i, tok := range tokens {
		if tok.sep {
			if i > start {
				segments = append(segments, tokens[start:i])
			}
			start = i + 1
		}
	}
	if start < len(tokens) {
		segments = append(segments, tokens[start:])
	}
	return segments
}

func isEnvAssignmentToken(tok shellToken) bool {
	return !tok.quoted && strings.Contains(tok.value, "=") && !strings.HasPrefix(tok.value, "-")
}

func isShellWrapperCommand(cmd string) bool {
	base := cmd
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	return slices.Contains([]string{"sh", "bash", "zsh", "dash"}, base)
}

func isShellCommandFlag(flag string) bool {
	return flag == "-c" || flag == "-lc" || flag == "-ec" || flag == "-ic"
}

func isGitCommandToken(cmd string) bool {
	return cmd == "git" || strings.HasSuffix(cmd, "/git")
}
