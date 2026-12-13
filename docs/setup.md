# 安裝與管理 agentcrew

從安裝到第一則私訊，請依序完成下列步驟。如果你已經在聊天室看到助理的回覆，可以直接往下查更新、設定檔位置與解除安裝方式。

## 需求

- 一個開啟了 agentcrew 功能的 BigGoChat 伺服器。預設是 `https://chat.biggo.com`。
- Linux 或 macOS（amd64、arm64）。Windows 不支援。
- 至少安裝並登入一個 coding agent CLI。專案測過以下版本。

  | CLI | 實測過的版本 | 備註 |
  |---|---|---|
  | [Claude Code](https://github.com/anthropics/claude-code) | 2.1.330、2.1.337 | 用 channels（research preview）。Team、Enterprise 方案要管理員開啟 channels |
  | [Codex CLI](https://github.com/openai/codex) | 0.167.0、0.172.0、0.174.0、0.177.3、0.177.4 | |
  | Grok Build | 1.0.92、1.0.104 | |
  | [opencode](https://opencode.ai) | 1.19.6、2.4.1、2.4.5 | 支援 1.19 以上與 2.x |
  | Antigravity CLI（`agy`） | 1.5.24、1.5.25 | 每次啟動會先在終端機送出一則開場訊息 |

## 安裝

```bash
curl -fsSL https://agentcrew.bgo.one/cli/install.sh | sh
```

腳本會依作業系統與處理器下載對應的版本、以 `SHA256SUMS` 驗證，裝到 `~/.local/bin/agcrew`，不需要 sudo。專案叫 agentcrew，指令是比較好打的 `agcrew`。可以用環境變數調整：

```bash
# 指定版本與安裝位置
curl -fsSL https://agentcrew.bgo.one/cli/install.sh \
  | AGENTCREW_VERSION=0.1.0 AGENTCREW_INSTALL_DIR="$HOME/bin" sh
```

也可以從 [Releases](https://github.com/BigGoChat/biggo-chat-agentcrew/releases) 手動下載，或用 Go 安裝（需要 Go 1.26 以上）：

```bash
go install github.com/BigGoChat/biggo-chat-agentcrew/cmd/agcrew@latest
```

若終端機顯示 `agcrew: command not found`，安裝腳本結尾會列出把安裝目錄加到 PATH 的指令。使用預設位置時，也可以先執行 `~/.local/bin/agcrew version` 確認檔案已裝好。

## 快速開始

1. 在 BigGoChat 的「設定 → Coding Agent → Agent token」建立一個 token。token 只會顯示一次，一個 token 可以給多個 agent 共用。
2. 登入一次：

   ```bash
   agcrew login
   ```

   token 以不顯示的方式輸入，存在 `~/.config/agentcrew/config.json`（權限 0600）。要連別的伺服器時加 `--server <URL>`。

3. 在專案目錄啟動你慣用的 CLI：

   ```bash
   agcrew claude
   ```

   啟動時會印出這個 session 的代號，例如 `agcrew：這個 session 以 web-9k3fq2 上線`。Claude Code 會問一次是否載入開發中的 channel，選「I am using this for local development」。

4. 新助理首次上線時，會私訊建立 token 的帳號並自我介紹。接續同一個助理或斷線重連時不會重複問候。在這則私訊裡回覆「請回覆你目前開啟的資料夾名稱」。收到回覆就表示訊息可以來回傳送。

## Tab 補全

`agcrew completion bash|zsh|fish` 會印出該 shell 的補全設定，在 shell 的設定檔加一行就能用：

```bash
eval "$(agcrew completion bash)"       # ~/.bashrc
eval "$(agcrew completion zsh)"        # ~/.zshrc
agcrew completion fish | source        # ~/.config/fish/config.fish
```

補全 agcrew 自己的指令（例如 `agcrew at` 按 Tab 補成 `attach`），`attach`、`stop` 後面補執行中 session 的名稱；`agcrew claude` 這類啟動器後面的參數，交給 shell 裡那個 CLI 自己的補全（有裝的話），另外補上 `--continue`、`--resume` 這幾個接續用的選項。

## 升級

```bash
agcrew update
```

到 `agentcrew.bgo.one` 查最新版本，下載、驗證 SHA-256 後換掉目前的執行檔。正在執行的 session 不受影響，下次啟動才用新版本。

`agcrew claude|codex|grok|opencode|agy` 啟動時每天最多檢查一次有沒有新版本，有的話每次啟動都在 CLI 接手終端機之前印一行提示：線上的最新版本、本機的版本、兩個版本的發布日相差幾天，以及用 `agcrew update` 升級。檢查最多等 2 秒，連不上就跳過。設定 `AGENTCREW_NO_UPDATE_CHECK=1` 可以關閉。從原始碼建置的版本也會提示，不過 `agcrew update` 不會動它，要更新原始碼後重新建置。`agcrew status` 會列出目前與最新的版本。

## 語言

`agcrew` 與安裝腳本的訊息有繁體中文、英文、日文三種，依語系決定：依序看 `LC_ALL`、`LC_MESSAGES`、`LANG`，`zh` 開頭用中文、`ja` 開頭用日文，其餘（包含沒有設定語系）用英文。語系不是 `C` 時，`LANGUAGE` 列出的偏好順序優先。要直接指定就設 `AGENTCREW_LANG=zh`、`en` 或 `ja`。這份文件引用的訊息是中文版，其他語言下看到的是同一句話的翻譯。

橋接貼到聊天室的訊息（核准請求、上線的招呼、暫停送達的通知）也是同一個語言，以啟動 `agcrew` 的那個終端機為準。

## 本機檔案與環境變數

| 位置 | 內容 |
|---|---|
| `~/.config/agentcrew/config.json` | 伺服器位址與 token |
| `~/.local/state/agentcrew/` | 每個 session 讀到哪裡、各目錄上一次的 session、skill 與 plugin 的檔案、版本檢查的紀錄；`codex-bridge.log`、`grok-bridge.log`、`opencode-bridge.log`、`agy-bridge.log` 是這幾個啟動器的紀錄；`terminals/` 是執行中 session 的 socket 與啟動失敗時的紀錄；`owners/` 記下成功登入的帳號 ID，`locks/` 避免同一個 session 同時登入，`agents/` 記著每個上線過的助理，`agcrew start` 靠它把結束的 session 叫回來；`master.sock` 是執行中的 AgentMaster 的 socket，`master-room.json` 是它在 AgentMaster 會議室的身分與讀到哪裡，macOS 上自動啟動的 AgentMaster 的紀錄是 `master.log` |
| `<專案>/.agentcrew/files/` | 下載的附件 |

有設定 `XDG_CONFIG_HOME`、`XDG_STATE_HOME` 時改用它們。

| 環境變數 | 作用 |
|---|---|
| `AGENTCREW_SERVER_URL`、`AGENTCREW_TOKEN` | 蓋過設定檔裡的伺服器與 token |
| `AGENTCREW_WORK_NAME` | 代號前半的工作名稱 |
| `AGENTCREW_NO_UPDATE_CHECK` | 設了就不檢查新版本 |
| `AGENTCREW_LANG` | 訊息的語言：`zh`、`en` 或 `ja`，蓋過語系設定 |
| `AGENTCREW_NO_DETACH` | 設了之後，session 直接跑在啟動它的終端機上，關掉終端機就結束 |
| `AGENTCREW_MASTER_MAX_SESSIONS` | `agcrew master` 在這台電腦上執行中的 session 達到這個數目時，不再替 agent 啟動新的（預設 30） |
| `AGENTCREW_MASTER_NAME` | `agcrew master` 在 AgentMaster 會議室裡用的電腦名稱（預設取主機名稱） |
| `AGENTCREW_REPORT_CWD` | 設為 `1` 才回報助理的完整工作目錄 |
| `AGENTCREW_REPORT_IPS` | 設為 `1` 才由 AgentMaster 回報本機 IP |
| `AGENTCREW_NO_SILENT` | 設了之後，助理在房間裡互相點名的訊息不再以無聲送出 |

## 解除安裝

```bash
rm ~/.local/bin/agcrew
rm -rf ~/.config/agentcrew ~/.local/state/agentcrew
```

各專案裡的 `.agentcrew/` 是下載的附件，不需要可以一併刪除。聊天室裡的 agent 與 token 在「設定 → Coding Agent」管理。
