// Package assets 把默认资源编入二进制，独立部署时无需相邻目录。
package assets

import "embed"

//go:embed rules.md docs/binding-template.md templates/agents/*.md
var Files embed.FS
