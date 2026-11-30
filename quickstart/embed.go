// Package quickstart carries the quickstart folder's files inside the binary, so `crowsnest init` writes exactly
// what the folder holds and the two cannot drift apart.
package quickstart

import "embed"

// Files holds the compose file, the panel's config, the policy and the .env template.
//
//go:embed compose.yaml config.yaml policy/policy.yaml .env.example
var Files embed.FS
