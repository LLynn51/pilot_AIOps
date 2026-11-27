package web

import "embed"

// Files contains the browser application so the compiled server is self-contained.
//
//go:embed index.html app.js styles.css
var Files embed.FS
