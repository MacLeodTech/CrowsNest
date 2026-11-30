// Package quickstart carries the quickstart folder's files inside the binary, so `crowsnest init` writes exactly
// what the folder holds and the two cannot drift apart.
package quickstart

import "embed"

// Files holds the compose file, the panel's config, the policy, the .env template and the host firewall helper for LAN (macvlan) games.
//
//go:embed compose.yaml config.yaml policy/policy.yaml .env.example lan-firewall.sh
var Files embed.FS
