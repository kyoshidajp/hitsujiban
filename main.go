// hitsujiban は herdr で動いている Claude Code のセッションを一覧するダッシュボードを開く。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/kyoshidajp/hitsujiban/internal/herdr"
	"github.com/kyoshidajp/hitsujiban/internal/monitor"
	"github.com/kyoshidajp/hitsujiban/internal/server"
	"github.com/kyoshidajp/hitsujiban/internal/state"
	"github.com/kyoshidajp/hitsujiban/internal/summary"
)

// stateRetention は見出しと状況を残す期間。これより前に作ったものは起動時に消す。
const stateRetention = 30 * 24 * time.Hour

func main() {
	port := flag.Int("port", 7465, "待ち受けるポート（127.0.0.1 だけで待ち受ける）")
	interval := flag.Duration("interval", 5*time.Second, "herdr と会話ログを読む間隔")
	open := flag.Bool("open", true, "起動したらブラウザでダッシュボードを開く")
	terminal := flag.String("terminal", os.Getenv("__CFBundleIdentifier"), "ペインに移動したあと前に出すアプリのバンドル ID（macOS だけ。空なら前に出さない）")
	flag.Parse()

	if err := run(*port, *interval, *open, *terminal); err != nil {
		fmt.Fprintln(os.Stderr, "hitsujiban:", err)
		os.Exit(1)
	}
}

func run(port int, interval time.Duration, open bool, terminal string) error {
	socket := os.Getenv("HERDR_SOCKET_PATH")
	if socket == "" {
		return errors.New("HERDR_SOCKET_PATH が設定されていません。herdr のペインの中で起動してください")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cacheDir := filepath.Join(home, ".cache", "hitsujiban")
	st, err := state.Load(filepath.Join(cacheDir, "state.json"))
	if err != nil {
		return err
	}
	if _, err := st.Prune(time.Now().Add(-stateRetention)); err != nil {
		log.Printf("古い見出しを消せません: %v", err)
	}

	client := herdr.NewSocketClient(socket)
	mon := monitor.New(client, &summary.ClaudeCLI{Dir: cacheDir}, st, filepath.Join(home, ".claude", "projects"))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: server.New(mon, focusAndActivate(client.Focus, terminal), client.ClosePane, port), ReadHeaderTimeout: 5 * time.Second}

	go mon.Run(ctx, interval)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	fmt.Println("hitsujiban:", url)
	if open {
		openBrowser(url)
	}
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Println("終了しました")
	return nil
}
