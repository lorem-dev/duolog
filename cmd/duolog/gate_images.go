package main

import (
	"os"

	"github.com/lorem-dev/duolog/internal/adapter/codex"
	"github.com/lorem-dev/duolog/internal/adapter/kit"
	"github.com/lorem-dev/duolog/internal/core/policy"
)

func ownCodexImages(action *policy.Action, agent string, e hookEnvelope) {
	if agent != codex.Facts.Name || !isWorker() || os.Getenv("DUOLOG_RUN") == "" || os.Getenv(policy.TaskDirEnv) == "" || os.Getenv("DUOLOG_PEER") != "" {
		return
	}
	home, err := kit.Home(os.Environ(), codex.Facts.ConfigEnv, codex.Facts.ConfigDefault)
	if err != nil {
		return
	}
	// Only the outer hook envelope supplies the identity. Shell assignments
	// and tool_input fields cannot change the image directory.
	images := policy.CodexGeneratedImages(home, e.SessionID, os.Getenv(policy.ImageWritesEnv), e.Input.Command)
	if action.Kind == "exec" {
		action.Images = images
		return
	}
	if target := codexImageReadTarget(e); images.ReadFile(e.Cwd, target) {
		action.Kind, action.Target, action.Images = "read", target, images
	}
}

// These tool names normally stay unknown for Codex. Classify them only for a
// single verified file under the delegate's generated-image directory.
func codexImageReadTarget(e hookEnvelope) string {
	switch e.Tool {
	case "Read", "LS", "Grep":
	default:
		return ""
	}
	if e.Input.Glob != "" || e.Input.Notebook != "" || e.Input.File != "" && e.Input.Path != "" {
		return ""
	}
	if e.Input.File != "" {
		return e.Input.File
	}
	return e.Input.Path
}
