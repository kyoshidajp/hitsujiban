package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/kyoshidajp/hitsujiban/internal/monitor"
	"github.com/kyoshidajp/hitsujiban/internal/transcript"
)

// previewPort はプレビューで待ち受けるポート。動いている hitsujiban（既定 7465）とぶつからないよう分ける。
const previewPort = 7466

// TestManualPreview はモックアップと同じ偽のデータで画面を 60 秒間開く。HITSUJIBAN_PREVIEW=1 のときだけ動く。
func TestManualPreview(t *testing.T) {
	if os.Getenv("HITSUJIBAN_PREVIEW") != "1" {
		t.Skip("HITSUJIBAN_PREVIEW=1 のときだけ動く")
	}
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	pr := func(repo string, n int, url string) *transcript.PR {
		return &transcript.PR{Number: n, URL: url, Repository: repo}
	}
	src := &fakeSource{at: now, panes: map[string]bool{}, ws: []monitor.Workspace{
		{ID: "w2E", Name: "ブログ基盤の移行", Sessions: []monitor.Session{
			{PaneID: "w2E:p5", Status: monitor.StatusWait, LastActivity: ago(41 * time.Minute), Title: "画像の遅延読み込みを導入",
				Now:    "loading=\"lazy\" を付けると、最初に見える画像の表示まで遅れることを説明しました。次は、先頭の画像だけ対象から外すか決めてください。",
				Prompt: "最初に見える画像も遅延させて大丈夫？", PromptAt: ago(42 * time.Minute)},
			{PaneID: "w2E:p6", Status: monitor.StatusIdle, LastActivity: ago(3 * time.Hour), Title: "記事データの移行スクリプト作成",
				Now: "フロントマターを変換するスクリプトを作り、120 件の記事を変換しました。", Prompt: "下書きの記事も移行対象に含めて", PromptAt: ago(26 * time.Hour)},
		}},
		{ID: "w2M", Name: "CLIツール", Sessions: []monitor.Session{
			{PaneID: "w2M:p1", Status: monitor.StatusIdle, LastActivity: ago(5 * time.Minute), Title: "設定ファイルをTOMLに対応",
				Now:    "今の YAML の設定も読めるよう、拡張子で読み分ける方法を提案しました。次は、その方法で進めるか決めてください。",
				Prompt: "YAMLの設定ファイルも引き続き使える？", PromptAt: ago(18 * time.Minute),
				PR: pr("example/todo-cli", 42, "https://github.com/example/todo-cli/pull/42")},
			{PaneID: "w2M:p2", Status: monitor.StatusWork, SummaryState: monitor.SummaryPending, LastActivity: ago(time.Minute), Prompt: "サブコマンドのヘルプを一覧にして", PromptAt: ago(time.Minute)},
		}},
		{ID: "w2N", Name: "その他", Sessions: []monitor.Session{
			{PaneID: "w2N:p1", Status: monitor.StatusDone, LastActivity: ago(2 * time.Minute), Title: "不安定なE2Eテストを修正",
				Now:    "固定の待ち時間をやめ、要素が表示されるのを待つ書き方に変えました。10 回続けて通ることを確かめました。次は、PR の説明文を更新してよいか確認してください。",
				Prompt: "ときどき落ちるE2Eテストを調べて。sleepで待っている箇所がないかも確認して", PromptAt: ago(29 * time.Minute),
				PR: pr("example/web-app", 1287, "https://github.com/example/web-app/pull/1287")},
			{PaneID: "w2N:p5", Status: monitor.StatusIdle, LastActivity: ago(2 * time.Hour), Title: "リリースノートの下書き",
				Now: "v2.3.0 の変更点をまとめた下書きを docs/ に保存しました。", Prompt: "互換性のない変更を先頭にまとめて", PromptAt: ago(2 * time.Hour)},
			{PaneID: "w2N:p6", Status: monitor.StatusUnk, Title: "依存パッケージの更新", Now: "更新後のテストの結果を確認中です。",
				Prompt: "メジャーバージョンが上がるパッケージの変更点を確認して", PromptAt: ago(14 * time.Minute),
				PR: pr("example/web-app", 1288, "https://github.com/example/web-app/pull/1288")},
		}},
		{ID: "w2P", Name: "検索が遅い", Sessions: []monitor.Session{
			{PaneID: "w2P:p1", Status: monitor.StatusWait, LastActivity: ago(3 * time.Minute), Title: "検索APIの遅延原因を調査",
				Now:    "記事の検索でインデックスが使われず、全件を走査していることを見つけました。次は、インデックスを追加してよいか決めてください。",
				Prompt: "検索APIで時間がかかっている箇所を特定して", PromptAt: ago(16 * time.Minute),
				PR: pr("example/web-app", 1290, "https://github.com/example/web-app/pull/1290")},
		}},
	}}
	for _, w := range src.ws {
		for _, s := range w.Sessions {
			src.panes[s.PaneID] = true
		}
	}
	focus := func(_ context.Context, pane string) error {
		t.Logf("focus %s", pane)
		return nil
	}
	closePane := func(_ context.Context, pane string) error {
		t.Logf("close %s", pane)
		return nil
	}
	// 待ち受けに失敗したまま別のサーバーの画面を見ないよう、先に Listen してテストを止める。
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", previewPort))
	if err != nil {
		t.Fatalf("プレビューを待ち受けられません: %v", err)
	}
	srv := &http.Server{Handler: New(src, focus, closePane, previewPort)}
	go srv.Serve(ln)
	t.Logf("プレビュー: http://127.0.0.1:%d/", previewPort)
	time.Sleep(60 * time.Second)
	srv.Close()
}
