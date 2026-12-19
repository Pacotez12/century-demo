package web

import "embed"

//go:embed index.html
var IndexHTML []byte

//go:embed index.html app.js i18n.js logic.js
var Files embed.FS
