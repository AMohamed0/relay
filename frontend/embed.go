// Package frontend holds the window's built pages.
//
// The dist folder is made by "npm run build". Until then it holds only a
// placeholder, so the Go code compiles on a fresh checkout.
package frontend

import "embed"

// Assets is the built window, served to the webview.
//
//go:embed all:dist
var Assets embed.FS
