package cli

import (
	"errors"
	"maps"
	"path/filepath"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// sessionResolution is the account the Claude Code session around this process runs on. claude obeys
// only CLAUDE_CONFIG_DIR, so claims, markers and CLAUDE_CODE_MULTI_ACCOUNT say nothing about it.
//
// transcript is the path Claude Code gives to hooks and status lines, empty when there is none. It
// lies in the session's config directory, which matters because Claude Code can be told to remove
// CLAUDE_CONFIG_DIR from the environment of its children. When the two disagree it is an error.
func (e *Env) sessionResolution(transcript string) (*ma.Resolution, error) {
	std := filepath.Join(e.Home, ".claude")
	dir := e.Vars[ma.EnvConfigDir]
	if home := transcriptConfigDir(transcript); home != "" {
		switch {
		case dir == "" && home != std:
			dir = home
		case dir != "" && filepath.Clean(dir) != home:
			return nil, errors.New("CLAUDE_CONFIG_DIR and the transcript name different config directories")
		}
	}
	in := e.Inputs()
	in.Env = maps.Clone(e.Vars)
	delete(in.Env, ma.EnvMultiAccount)
	if dir != "" {
		in.Env[ma.EnvConfigDir] = dir
	} else {
		delete(in.Env, ma.EnvConfigDir)
		in.Env[ma.EnvMultiAccount] = "default"
	}
	return ma.Resolve(in, ma.ResolveOptions{})
}

// transcriptConfigDir is the config directory of <config dir>/projects/<slug>/<id>.jsonl, or of a
// file deeper in the slug folder, as those of subagents are. Empty when the path is something else.
func transcriptConfigDir(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	for d := filepath.Dir(filepath.Clean(path)); d != filepath.Dir(d); d = filepath.Dir(d) {
		if filepath.Base(d) == "projects" {
			return filepath.Dir(d)
		}
	}
	return ""
}

// transcriptOf is the transcript_path of a hook or status line payload.
func transcriptOf(payload any) string {
	m, _ := payload.(map[string]any)
	s, _ := m["transcript_path"].(string)
	return s
}
