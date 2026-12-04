# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 概要

hitsujiban は [herdr](https://herdr.dev/) で動いている Claude Code のセッションをブラウザで一覧するダッシュボードです。
Go の単一バイナリで、外部依存はありません（標準ライブラリだけ）。
画面（`web/`）は `go:embed` でバイナリに埋め込みます。

## コマンド

```sh
go build -o hitsujiban .          # ビルド（/hitsujiban は .gitignore 済み）
go test ./...                     # 全テスト
go test ./internal/monitor -run TestNeedsSummary   # 1 つのテストだけ動かす
go vet ./...
```

実行には環境変数 `HERDR_SOCKET_PATH` が必要です。herdr のペインの中で起動してください。

環境変数を付けたときだけ動く手動確認用のテストがあります。

- `HITSUJIBAN_PREVIEW=1 go test ./internal/server -run TestManualPreview -v`: 偽のデータで画面を http://127.0.0.1:7466/ に 60 秒間配信します。herdr がなくても画面を確認できます。動いている hitsujiban（7465）とぶつからないよう、ポートを分けています。
- `HITSUJIBAN_REAL_LOGS=1 go test ./internal/transcript -run TestRealLogs -v`: 手元の `~/.claude/projects` にある最新 5 件の会話ログを解析した結果を出力します。

## アーキテクチャ

データは次の順に流れます。

1. `internal/herdr`: herdr の Unix ソケットに 1 行の JSON を送り、1 行の応答を受け取ります。workspace の一覧、agent の一覧、ペインへの移動（focus）、ペインを閉じる操作（`pane.close`）を扱います。テストでは `herdr.Client` インターフェースを偽物に差し替えます。
2. `internal/transcript`: `~/.claude/projects/*/<セッションID>.jsonl` を `Tail` で前回の位置から読み進めます。人の発言、Claude の応答、`last-prompt`、`pr-link` の記録を `Transcript` に集めます。`Revision()`（人の発言数と応答数の合計）が増えたかどうかで、会話が進んだと判断します。
3. `internal/monitor`: `Poll` を `-interval` ごとに呼び、herdr の agent のうち `agent == "claude"` のものについて会話ログを読み、`[]Workspace` のスナップショットを作ります。herdr の `agent_status` は `MapStatus` で `wait`/`done`/`work`/`idle`/`unk` に変換します。要約はキュー（チャネル）に積み、`summaryWorkers`（2）個の goroutine のワーカーで処理します。同じセッションの要約は `queued` で 1 件に絞ります。要約に失敗したセッションは `retryAfter`（1 分）のあいだ再試行しません。
4. `internal/summary`: `claude -p --model haiku` を子プロセスで呼び、`--json-schema` で `title`/`now` を受け取ります。設定・hook・MCP・スラッシュコマンド・ツールを止めて呼び、herdr の環境変数（`HERDR_*`）を子プロセスに渡しません。herdr の連携 hook が要約用の呼び出しに反応しないようにするためです。
5. `internal/state`: 要約の結果を `~/.cache/hitsujiban/state.json` に保存します。`Entry.Revision` と現在の `Revision()` を比べて、作り直すかを決めます（`monitor.NeedsSummary`）。応答の途中（`working`）は作り直しません。最後の発言にまだ応答がなければ、発言から `answerGrace`（30 秒）のあいだ待ちます。herdr が `working` に変わる前に要約を作らないためです。30 日（`stateRetention`）より前に作った `Entry` は起動時に `Prune` で消します。
6. `internal/server`: `GET /api/sessions` でスナップショットを JSON で返し（直近の `Poll` が herdr から読めなければ理由を `herdr_error` に入れます）、`POST /api/sessions/{pane}/focus` でペインに移動し、`POST /api/sessions/{pane}/close` でペインを閉じてセッションを終了します。どちらも直近のスナップショットにあるペインだけを受け付けます。DNS rebinding 対策として Host ヘッダーを確かめ、GET と HEAD 以外は自分の Origin からの要求だけを受け付けます。
7. `web/app.js`: 3 秒ごとに `/api/sessions` を取得して描画します。フィルタ、並び順（herdr の順／急ぐ順）、表示形式（カード／表）、通知の有効・無効は localStorage に保存します。前回の取得から返事待ちか完了に変わったセッションをブラウザ通知で知らせ（`notifyChanges`）、favicon に件数を出します（`updateFavicon`）。
   カードの × は確認ダイアログ（`#end`）を開き、「終了する」で close API を呼びます。閉じたペインは、herdr の一覧から消えるまで `ended` で画面から外します。
   通知は Service Worker（`web/sw.js`）から出し、クリックも `sw.js` が受けて focus API を呼びます。通知を出したページがなくなっていてもペインに移動でき、Chrome がサイトを新しいウインドウで開くこともありません。

`main.go` が各部品をつなぎます。ペインに移動したあと、`-terminal` で指定したアプリを `open -b` で前に出す処理は `activate.go` にあります（macOS だけ）。ブラウザを開く処理は `browser.go` にあります。

`SummaryState`（`ready`/`pending`/`empty`/`failed`）は見出しがまだない理由を画面で区別するための状態です。見出しがあれば `ready` です。

## 慣習

- コード中のコメント、ログ、エラーメッセージ、README は日本語で書きます。
- OS ごとに分かれる処理（`browserCommand`、`activateCommand`）は、`goos` を引数にとる純粋な関数にしてテストします。
