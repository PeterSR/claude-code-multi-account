package cli

import (
	"errors"
	"path/filepath"

	ma "github.com/PeterSR/claude-code-multi-account-spec/go"
)

// sessionAccount is the account the Claude Code session around this process runs on. claude obeys
// only CLAUDE_CONFIG_DIR, so claims, markers and CLAUDE_CODE_MULTI_ACCOUNT say nothing about it.
//
// transcript is the path Claude Code gives to hooks and status lines, empty when there is none. It
// lies in the session's config directory, which matters because Claude Code can be told to remove
// CLAUDE_CONFIG_DIR from the environment of its children. When the two disagree it is an error.
func (e *Env) sessionAccount(d *ma.Detected, transcript string) (*ma.DetectedAccount, error) {
	if filepath.IsAbs(transcript) {
		a, err := ma.AccountOfFile(e.Inputs(), transcript, ma.AccountOfFileOptions{Detected: d})
		if err != nil {
			return nil, err
		}
		if a != nil && (d.Current == nil || a.Key != d.Current.Key) {
			if e.Vars[ma.EnvConfigDir] != "" {
				return nil, errors.New("CLAUDE_CONFIG_DIR and the transcript name different config directories")
			}
			return a, nil
		}
	}
	switch {
	case d.Current != nil:
		return d.Current, nil
	case e.Vars[ma.EnvConfigDir] != "":
		return nil, errors.New("CLAUDE_CONFIG_DIR is not a directory")
	}
	return ma.AccountAt(e.Inputs(), filepath.Join(e.Home, ".claude"), ma.DetectOptions{}) // not used yet
}

// transcriptOf is the transcript_path of a hook or status line payload.
func transcriptOf(payload any) string {
	m, _ := payload.(map[string]any)
	s, _ := m["transcript_path"].(string)
	return s
}
