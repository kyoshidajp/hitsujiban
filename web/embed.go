// Package web はダッシュボードの画面のファイルをバイナリに埋め込む。
package web

import "embed"

// FS は画面の HTML・CSS・JS（通知を受ける Service Worker を含む）と favicon。
//
//go:embed index.html style.css app.js sw.js favicon.svg
var FS embed.FS
