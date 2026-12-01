# hitsujiban

hitsujiban（羊番）は、[herdr](https://herdr.dev/) で動かしている Claude Code のセッションをブラウザで一覧するダッシュボードです。
セッションごとに状態、作業内容の見出し、最新の状況、最新のプロンプト、PR を 1 画面に出します。
カードや行をクリックすると、herdr でそのペインに移動します。
ヘッダーのベルのボタンで通知を有効にすると、セッションが返事待ちか完了に変わったときにブラウザ通知が届きます。通知をクリックすると、そのペインに移動します。

![hitsujiban のダッシュボード](docs/screenshot.png)

## インストール

リポジトリは private です。
Go のモジュールプロキシとチェックサムデータベースを通さずに GitHub から直接取得するよう、`GOPRIVATE` を設定します。

```sh
go env -w GOPRIVATE=github.com/kyoshidajp/hitsujiban
```

go コマンドは git でリポジトリを取得するため、git が GitHub の認証情報を使えるようにしておきます。
gh CLI でログインしていれば、次のコマンドで設定できます。

```sh
gh auth setup-git
```

設定が済んだら、インストールします。

```sh
go install github.com/kyoshidajp/hitsujiban@latest
```

## 使い方

herdr のペインの 1 つで起動すると、既定のブラウザでダッシュボードが開きます。

```sh
hitsujiban
# hitsujiban: http://127.0.0.1:7465/
```

herdr のソケット（環境変数 `HERDR_SOCKET_PATH`）を使うため、herdr のペインの外では起動できません。

| フラグ | 既定値 | 説明 |
|---|---|---|
| `-port` | `7465` | 待ち受けるポート。`127.0.0.1` だけで待ち受けます |
| `-interval` | `5s` | herdr と会話ログを読む間隔 |
| `-open` | `true` | 起動したらブラウザでダッシュボードを開きます。`-open=false` で開きません |
| `-terminal` | 環境変数 `__CFBundleIdentifier` の値 | カードや行をクリックしてペインに移動したあと、前に出すアプリのバンドル ID です（macOS だけ）。既定では herdr を起動したターミナル（Ghostty なら `com.mitchellh.ghostty`）を前に出します。`-terminal=` で前に出しません |

## 仕組み

- herdr から workspace と agent の一覧を読み、`agent == "claude"` のセッションの会話ログ（`~/.claude/projects/*/<セッションID>.jsonl`）を読みます。
- Claude の応答が終わり、会話が進んだセッションだけ、`claude -p --model haiku` で見出しと最新の状況を作ります。`--no-session-persistence` を付けて呼ぶため、要約の会話ログは残りません。
- 見出しと状況は `~/.cache/hitsujiban/state.json` に保存し、再起動しても作り直しません。30 日より前に作ったものは、起動したときに消します。

## herdr の連携 hook

状態（返事待ち・作業中など）の表示は herdr の Claude 連携 hook に頼っています。
`herdr integration status` で古いと出たら、`herdr integration install claude` で更新してください。

## ライセンス

[MIT License](LICENSE) です。
