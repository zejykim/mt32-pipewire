package mididashboard

import "embed"

// StaticFS embeds the static web UI assets as a fallback when no external static directory is provided.
//
//go:embed static
var StaticFS embed.FS
