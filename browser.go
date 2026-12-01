package main

import (
	"log"
	"os/exec"
	"runtime"
)

// browserCommand は goos で url を既定のブラウザで開くコマンドを返す。開き方が分からなければ nil。
func browserCommand(goos, url string) []string {
	switch goos {
	case "darwin":
		return []string{"open", url}
	case "linux", "freebsd", "openbsd", "netbsd":
		return []string{"xdg-open", url}
	case "windows":
		return []string{"rundll32", "url.dll,FileProtocolHandler", url}
	default:
		return nil
	}
}

// openBrowser は url を既定のブラウザで開く。開けなくても起動は続ける。
func openBrowser(url string) {
	args := browserCommand(runtime.GOOS, url)
	if args == nil {
		return
	}
	if err := exec.Command(args[0], args[1:]...).Start(); err != nil {
		log.Printf("ブラウザを開けません: %v", err)
	}
}
