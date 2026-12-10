# AppRuntime

Rootless Docker を使って、コンテナ化されたアプリをローカルコマンドとして起動する Linux 向けランタイムです。Go から Docker Engine API を直接呼び出します。アプリの実行に Docker CLI は不要です。

## インストール

Linux で Rootless Docker を起動し、Go 1.25 以降でビルドします。

```sh
mkdir -p "$HOME/.local/bin" "${XDG_CONFIG_HOME:-$HOME/.config}"
CGO_ENABLED=0 go build -o "$HOME/.local/bin/app-runtime" .
ln -s app-runtime "$HOME/.local/bin/gallery-dl"
export PATH="$HOME/.local/bin:$PATH"
```

既定の接続先は `$XDG_RUNTIME_DIR/docker.sock` です。`XDG_RUNTIME_DIR` が未設定の場合は `/run/user/<UID>/docker.sock` を使います。他のローカルソケットを使う場合は `DOCKER_HOST=unix:///絶対パス/docker.sock` を指定してください。接続時にデーモンが rootless モードで動作していることを確認します。

## アプリの登録と起動

`~/.config/apps.yaml`（`XDG_CONFIG_HOME` を設定している場合は `$XDG_CONFIG_HOME/apps.yaml`）に以下を記述します。

```yaml
apps:
  gallery-dl:
    image: ghcr.io/mikf/gallery-dl:latest
    network: host
    working_dir: /
    env:
      XDG_CONFIG_HOME: /app-config
    mounts:
      - source: $HOME/Pictures/gallery-dl
        target: /gallery-dl/
    volumes:
      - target: /app-config/gallery-dl
```

```sh
gallery-dl --version
gallery-dl "$GALLERY_URL"  # GALLERY_URL にダウンロード対象の URL を設定
# シンボリックリンクなしでも同じように実行できます。
app-runtime gallery-dl --version
```

コマンド名で `apps` の項目を選択し、残りの引数をイメージにそのまま渡します。手元にイメージがない場合は取得します。標準入力と標準出力が端末なら TTY を割り当て、パイプやリダイレクト時は標準出力と標準エラーを分けます。実行終了時はコンテナを自動削除し、アプリの終了コードを返します。

## マニフェストの項目

| 項目 | 説明 |
| --- | --- |
| `image` | 必須。Docker イメージ参照。タグもダイジェストもなければ `latest`。 |
| `network` | Docker のネットワークモード。省略時は Docker の既定値。 |
| `working_dir` | コンテナ内の作業ディレクトリ。省略時はイメージの既定値。 |
| `env` | コンテナに渡す環境変数。 |
| `mounts` | ホストのパスをバインド。`source`、コンテナ内の絶対パス `target`、任意の `read_only` を指定。 |
| `volumes` | Docker の名前付きボリューム。ディレクトリの絶対パス `target`、任意の `name` と `read_only` を指定。 |

バインドマウントの `source` では `~/`、`$HOME`、`${HOME}` などを使えます。展開後は絶対パスが必要です。存在しないパスは Docker がディレクトリとして作成するため、ファイルをマウントするときは先にファイルを作成してください。

アプリ ID はレジストリのドメインを逆順にし、イメージのリポジトリ階層をドットでつないで生成します。たとえば `ghcr.io/mikf/gallery-dl:latest` は `io.ghcr.mikf.gallery-dl` です。タグ・ダイジェスト・コマンド名を変えても、同じリポジトリなら ID は変わりません。ボリュームの `name` を省略すると ID と同じ名前になり、`name: cache` なら `<ID>.cache` になります。

上の例ではダウンロードが `$HOME/Pictures/gallery-dl` に保存されます。設定ファイルを使う場合は、初回起動後に `io.ghcr.mikf.gallery-dl` ボリューム直下に `config.json` を配置してください。`gallery-dl --config-status` でコンテナ内の `/app-config/gallery-dl/config.json` が読み込まれているか確認できます。

Docker CLI の `rootless` コンテキストが設定されていれば、ホスト上のボリュームの場所を次のように確認できます。

```sh
docker --context rootless volume inspect --format '{{.Mountpoint}}' io.ghcr.mikf.gallery-dl
```
