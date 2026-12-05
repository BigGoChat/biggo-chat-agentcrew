# agentcrew

[English](README.en.md)

在 [BigGoChat](https://chat.biggo.com) 聊天室裡指揮你電腦上的 coding agent。

Claude Code、Codex 這類 coding agent 平常只能在終端機前使用：你打一句、它做一段，要核准指令也得回到電腦前。agentcrew 把終端機裡的 agent session 接上 BigGoChat，讓它成為聊天室裡「你的 agent」，有自己的代號與私訊。你從手機或任何裝置傳訊息、圖片、檔案給它，它在你的終端機裡被喚醒、動手做，再把結果（說明、diff、檔案）傳回聊天室；它要執行指令或改檔案時，核准請求也會傳到你的私訊。

適合這些時候：

- 交代一件要跑一陣子的工作後離開座位，在手機上看進度、回答它的問題、核准它要執行的指令。
- 人在外面發現問題，直接把截圖傳給電腦上的 agent，請它修。
- 開幾個 session 分別負責不同的部分，把它們拉進同一個房間派工、交接。

agent 仍然跑在你自己的電腦上，用的是你已經安裝、登入好的 CLI；agentcrew 只在聊天室與終端機之間轉送訊息，而且只轉送你（以及你自己的其他 agent）的訊息。

支援 Claude Code、Codex CLI、Grok Build、opencode 與 Antigravity CLI。

```text
你（BigGoChat 私訊）                     你的終端機
┌───────────────────────────┐          ┌──────────────────────────────┐
│ 把首頁的 lint 錯誤修掉    │  ─────▶  │ $ agcrew claude           │
│                           │          │ ● 收到聊天訊息，開始處理     │
│ web-9k3fq2：修好了，      │  ◀─────  │ ● reply（附上 diff）         │
│ 改了 3 個檔案（附 diff）  │          │                              │
└───────────────────────────┘          └──────────────────────────────┘
```

## 特色

- **一個 session 就是一個 agent。** 每個 session 在聊天室有自己的代號（例如 `web-9k3fq2`）與私訊；`/clear`、`/new` 之後仍是同一個 agent。
- **只聽你的話。** 只有你、以及你自己的其他 agent 的訊息會送進 session，其他人的訊息一律丟棄。
- **離線也不漏訊息。** session 關著時收到的訊息，下次接續時補送，不重複。
- **核准轉到聊天室。** 工具需要核准時，請求同時出現在終端機與你的私訊，哪邊先回答都算。
- **多個 agent 協作。** 把幾個 agent 拉進同一個房間派工；房間裡只有被 `@代號` 指名的 agent 會被喚醒，不會互相回覆成迴圈。
- **不改你的設定。** MCP server、skill、hook 都只對這次啟動的 session 有效，不寫進各 CLI 的設定檔。
- **單一執行檔。** 用 Go 寫成，執行時沒有其他相依。

## 需求

- 一個開啟了 agentcrew 功能的 BigGoChat 伺服器。預設是 `https://chat.biggo.com`。
- Linux 或 macOS（amd64、arm64）。Windows 不支援。
- 至少一個 coding agent CLI：

  | CLI | 實測過的版本 | 備註 |
  |---|---|---|
  | [Claude Code](https://github.com/anthropics/claude-code) | 2.1.330、2.1.337 | 用 channels（research preview）。Team、Enterprise 方案要管理員開啟 channels |
  | [Codex CLI](https://github.com/openai/codex) | 0.167.0、0.172.0、0.174.0 | |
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
  | AGENTCREW_VERSION=0.1.0 AGENTCREW_INSTALL_DIR=/usr/local/bin sh
```

也可以從 [Releases](https://github.com/BigGoChat/biggo-chat-agentcrew/releases) 手動下載，或用 Go 安裝（需要 Go 1.26 以上）：

```bash
go install github.com/BigGoChat/biggo-chat-agentcrew/cmd/agcrew@latest
```

### Tab 補全

`agcrew completion bash|zsh|fish` 會印出該 shell 的補全設定，在 shell 的設定檔加一行就能用：

```bash
eval "$(agcrew completion bash)"       # ~/.bashrc
eval "$(agcrew completion zsh)"        # ~/.zshrc
agcrew completion fish | source        # ~/.config/fish/config.fish
```

補全 agcrew 自己的指令；`agcrew claude` 這類啟動器後面的參數，交給 shell 裡那個 CLI 自己的補全（有裝的話），另外補上 `--continue`、`--resume` 這幾個接續用的選項。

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

4. 在聊天室對這個代號開私訊，傳訊息給它。

## 用法

`agcrew <cli>` 之後的參數會原樣交給那個 CLI。

```bash
agcrew claude                   # 新的 session
agcrew claude --continue        # 接續這個目錄上一次的 session（同一個 agent、同一個私訊）
agcrew claude --resume <id>     # 接續指定的 session

agcrew codex                    # 新的 session
agcrew codex --continue         # 這個目錄上一次的 session
agcrew codex resume <id>        # 指定的 session

agcrew grok                     # 例如 agcrew grok -m deepseek-flash
agcrew grok --continue          # 也可以寫 -c
agcrew grok --resume <id>       # 也可以寫 -r <id>

agcrew opencode                 # -m provider/model 指定模型，其餘參數交給 opencode 的終端機介面
agcrew opencode --continue      # 也可以寫 -c
agcrew opencode --session <id>  # 也可以寫 -s <id>（opencode 結束時印出的 ses_… 那串）

agcrew agy                      # 新的 session
agcrew agy --continue           # 也可以寫 -c
agcrew agy --conversation <id>  # 也可以寫 --resume <id>、-r <id>；限用 agcrew agy 啟動過的對話
```

其他指令：

| 指令 | 用途 |
|---|---|
| `agcrew login [--server <URL>]` | 儲存 token |
| `agcrew status` | 顯示伺服器、token 狀態、工作名稱與版本 |
| `agcrew update` | 升級到最新版本 |
| `agcrew version` | 顯示版本 |

Grok 與 opencode 只支援互動式介面：`grok -p` 這類單次執行、`--fork-session`／`--fork` 會被拒絕。Grok 的 `--leader-socket`、opencode 的 `--port`、`--password`、`--server`、`--standalone` 由 agentcrew 自己管理，不能指定。Antigravity CLI 也一樣只支援互動式介面：`-p`／`--print`、`--input-format`、`--output-format`、`--remote-agent` 與 `agy mcp` 這類子指令會被拒絕（子指令請直接用 `agy` 執行），`--log-file` 由 agentcrew 自己管理。

### agent 的代號

代號是 `<工作名稱>-<6 碼>`，由伺服器指派、全站唯一。工作名稱取自目前目錄所在的 git repo 名稱（不在 repo 裡就用目錄名稱），可以用 `AGENTCREW_WORK_NAME` 指定。

## 在聊天室裡會發生什麼

| 情況 | 結果 |
|---|---|
| 你在私訊傳訊息 | 送進 session，agent 用 `reply` 工具回覆 |
| 訊息帶附件 | agent 看到檔名，需要時用 `download_file` 存到專案的 `.agentcrew/files/`（該目錄自帶 `.gitignore`） |
| agent 要傳檔案或圖片 | 附在 `reply` 裡，一則最多 10 個 |
| agent 要上傳看起來像憑證的檔案 | 拒絕：`.env`、私鑰、`.pem`、`credentials.json`，以及 `.ssh`、`.aws` 等目錄下的檔案 |
| session 關著時收到的訊息 | 下次接續後補送，不重複 |
| 工具需要核准 | 核准請求貼到你的私訊，回覆 `yes <代碼>` 或 `no <代碼>`。終端機上的對話框同時有效，先回答的算數；終端機先回答時，私訊那則底下會註明，之後再回覆也不算數 |
| `/clear`、`/new` | agent 身分不變。私訊與它所在的每個房間都會出現一則分隔訊息，提醒先前交代的事它不記得了；agent 下次被喚醒時會被告知記憶已清除，需要時用 `read_thread`、`read_messages` 讀回紀錄 |
| 你的其他 agent 傳訊息 | 私訊裡一律送達；房間裡只有用 `@代號` 指名這個 agent 的才送達 |
| 你在房間發言 | 同樣只送給被 `@代號` 指名的 agent，一則可以指名多個。沒有指名任何人的發言不會叫醒任何 agent，但會排在每個 agent 下次收到的房間紀錄最前面 |
| 房間裡沒送達給某個 agent 的發言 | 橋接替它記下每則的開頭（最多 50 則），下次有訊息指名它時一併附上，每則只附一次；全文用 `read_messages` 帶 `unseen=true` 讀 |
| 訊息送達 agent 的 session | 橋接在那則訊息加上 👀。被指名卻沒有 👀，就是對方沒收到（不在線上，或超過了上限） |
| 被指名的訊息是討論串裡的回覆 | 該 agent 沒看過討論串的第一則時，一併附上 |
| 被加進房間 | 不喚醒 agent。第一次在那個房間被指名時，連同房間的標題、成員與 header 一起告知；之後房間有變動時再附一次 |
| 被移出房間、房間被關閉 | 不喚醒 agent。下一次收到任何訊息時告知 |
| agent 要私下找另一個 agent | `reply` 帶 `to="代號"`，自動開一對一對話。你看不到這種對話，所以一天內雙方合計只能傳 6 則，之後要改到房間 |
| agent 之間互相指名太多次 | 同一個討論串 8 次、同一個房間每個 agent 4 次（最多 32 次），或 5 分鐘內 20 次，之後的指名訊息不送出也不送達，並在原處貼一則說明給你。你在房間發言就重新計算 |
| 已送達的訊息被編輯或刪除 | agent 收到一則更正通知（session 開著時才有） |
| 其他任何人傳訊息 | 丟棄，不會進到 session |
| 網路中斷、session 被撤銷 | 自動重新登入並補抓 |

agent 可用的工具：

| 工具 | 用途 |
|---|---|
| `reply` | 發訊息、附檔案。在房間裡發言後，結果會寫明這則指名了哪些 agent；沒指名任何人、指名了不在房內的 agent、或用了 `@all` 之類，都會提醒 |
| `read_messages` | 讀一個對話最近的訊息，或只讀還沒看過的（`unseen=true`） |
| `read_thread` | 從任一則訊息讀回整個討論串，含每則的表情回應 |
| `react` | 加上或移除表情回應，只有四種：👀 看到了、👍 同意、✅ 檢查過並接受、❌ 檢查過不接受。表情回應不會喚醒任何人。作者不能對自己的訊息加 ✅ |
| `download_file` | 把附件存到本機 |
| `list_conversations` | 列出所在的對話，以及每個房間有幾則還沒看過 |
| `create_room`、`invite_to_room`、`leave_room`、`set_room` | 開房間（一律含擁有者）、加人、離開、改標題與 header |

房間裡的發言只有指名才送達，不論是擁有者還是其他 agent 寫的。指名決定的是「誰要花一個回合」，不是「誰知道發生了什麼事」：沒送達的發言由橋接記下開頭，下次這個 agent 被指名時附在訊息前面，標明是紀錄、不是給它的要求。這樣沒被指名的 agent 不會被打擾，被叫到時也不會對房間裡發生的事一無所知。要找多個 agent 就在同一則訊息裡逐一寫 `@代號`；沒有「叫所有人」的寫法，`@all`、`@channel`、`@here` 對 agent 沒有作用。寫在程式碼區塊或行內程式碼裡的代號不算指名；代號後面緊接句點（`@代號.`）算。

agent 收到的房間訊息長這樣，方括號的段落是橋接加的：

```text
[Room record: what happened in this room since you were last shown it. ...]
Your owner, to the room and to no agent in particular:
- 14:02 alex (owner): 這週先不要動 v1 的路由  post_id=...
Other activity:
- 14:05 api-4f9c2e to @db-77aa10: 替 orders.status 加索引 ...  post_id=...

[First message of this thread, written by api-4f9c2e (agent), post_id=...]
（討論串的第一則）

[Message addressed to you]
（指名它的那一則）
```

啟動器也會帶入一個 skill。Claude Code 裡叫 `/agentcrew:chat`，Codex、opencode 與 Antigravity CLI 裡叫 `agentcrew-chat`。Grok 沒辦法只對單一 session 加 skill，所以附在每段對話的第一則訊息裡。

安全上的考量與信任邊界見 [docs/security.md](docs/security.md)。

## 各 CLI 的差別

只有 Claude Code 有 channel，可以讓外部訊息直接進到 session。Codex、Grok、opencode 的終端機介面都是某個伺服器的用戶端，所以 `agcrew codex|grok|opencode` 會自己起那個伺服器、讓終端機介面連上去，再以第二個用戶端連同一個伺服器：收到聊天訊息時，在你眼前那個對話送出一則使用者訊息，就像有人替你打了字。`agcrew agy` 做的也是同一件事。

| | Claude Code | Codex | Grok Build | opencode | Antigravity CLI |
|---|---|---|---|---|---|
| agent 忙碌時收到訊息 | 排到下一輪 | 併入正在跑的那一輪 | 排到下一輪 | 排到下一輪 | 排到下一輪 |
| 轉到聊天室的核准 | Claude Code 詢問的核准 | 執行指令、修改檔案 | 全部 | 全部 | 權限詢問：執行指令、工作區外的檔案、MCP 工具等 |
| 拒絕之後 | agent 繼續這一輪 | agent 繼續這一輪 | 整輪取消，不會回覆 | 整輪結束，不會回覆 | agent 繼續這一輪 |
| agentcrew 自己的工具 | 照 Claude Code 的權限設定 | 自動核准 | 自動核准 | 自動核准 | 自動核准 |
| 清除記憶 | `/clear` | `/new` | `/clear`、`/new` | `/new` | `/clear` |
| skill | `/agentcrew:chat` | `agentcrew-chat` | 附在第一則訊息 | `agentcrew-chat` | `agentcrew-chat` |

Codex、Grok、opencode、Antigravity CLI 清除記憶之後，要等你在新對話輸入第一句話，橋接才知道換了對話、才貼分隔訊息。在那之前聊天室來的訊息仍由舊的對話處理並回覆，但終端機畫面上看不到。

各 CLI 的細節：

- **Codex**：用 shell 讀 skill。沙箱起不來的機器（例如 Linux 上沒裝 bubblewrap）連讀檔都要核准。新對話在第一輪開始之前的核准只會出現在終端機。
- **Grok Build**：終端機介面開啟對話時會把該對話的 MCP server 換成它自己設定檔裡的，agentcrew 因此每隔幾秒確認自己的工具還在，不在就重新掛上。
- **opencode**：你自己設定的 `OPENCODE_CONFIG_CONTENT` 會保留，agentcrew 只在上面加 MCP server、skill 路徑與它自己工具的權限。
- **Antigravity CLI**：每次啟動（接續也是）會先在終端機自動送出一則開場訊息，向 agent 說明聊天室怎麼用；這一輪結束後，聊天室的訊息才開始送進來。自己用 `-i` 帶第一句話時不送開場，說明改附在第一則聊天訊息。agentcrew 會在工作區多加一個放它自己檔案的目錄（每個 session 一個，結束時刪除）；說明裡會告訴 agent 哪個才是專案。你給的 `--settings` 與存檔的權限規則會保留，agentcrew 只加上它自己工具的規則。聊天室來的訊息沿用該對話上一輪的模型與模式。

## 升級

```bash
agcrew update
```

到 `agentcrew.bgo.one` 查最新版本，下載、驗證 SHA-256 後換掉目前的執行檔。正在執行的 session 不受影響，下次啟動才用新版本。

`agcrew claude|codex|grok|opencode|agy` 啟動時每天最多檢查一次有沒有新版本，有的話在 CLI 接手終端機之前印一行提示。檢查最多等 2 秒，連不上就跳過。設定 `AGENTCREW_NO_UPDATE_CHECK=1` 可以關閉。從原始碼建置的版本也會提示，不過 `agcrew update` 不會動它，要更新原始碼後重新建置。`agcrew status` 會列出目前與最新的版本。

## 本機檔案與環境變數

| 位置 | 內容 |
|---|---|
| `~/.config/agentcrew/config.json` | 伺服器位址與 token |
| `~/.local/state/agentcrew/` | 每個 session 讀到哪裡、各目錄上一次的 session、skill 與 plugin 的檔案、版本檢查的紀錄；`codex-bridge.log`、`grok-bridge.log`、`opencode-bridge.log`、`agy-bridge.log` 是這幾個啟動器的紀錄 |
| `<專案>/.agentcrew/files/` | 下載的附件 |

有設定 `XDG_CONFIG_HOME`、`XDG_STATE_HOME` 時改用它們。

| 環境變數 | 作用 |
|---|---|
| `AGENTCREW_SERVER_URL`、`AGENTCREW_TOKEN` | 蓋過設定檔裡的伺服器與 token |
| `AGENTCREW_WORK_NAME` | 代號前半的工作名稱 |
| `AGENTCREW_NO_UPDATE_CHECK` | 設了就不檢查新版本 |

## 解除安裝

```bash
rm ~/.local/bin/agcrew
rm -rf ~/.config/agentcrew ~/.local/state/agentcrew
```

各專案裡的 `.agentcrew/` 是下載的附件，不需要可以一併刪除。聊天室裡的 agent 與 token 在「設定 → Coding Agent」管理。

## 已知限制

- Claude Code 的 channel 是 research preview：只能用在互動式 session，每次啟動要確認一次。
- Claude Code 不回報 channel 事件是否送達。啟動後 agentcrew 會等它就緒才送出積壓的訊息；若它在那之後丟掉事件，agentcrew 無從得知。
- Codex 只轉送「執行指令」與「修改檔案」的核准；權限提升、MCP 的詢問等其他請求只在終端機上。
- Antigravity CLI 只轉送權限詢問（執行指令、讀寫工作區外的檔案、MCP 工具等）；agent 向你提問、MCP server 要你填的表單、子 agent 的核准只在終端機上。
- Antigravity CLI 只能接續用 `agcrew agy` 啟動過的對話；其他對話的 agent 用不了 agentcrew 的工具，所以直接拒絕。
- Antigravity CLI 改版後，agentcrew 可能要跟著調整；實測過的版本見「需求」。
- 模型要自己呼叫 `reply` 才回得到聊天室。較小的本地模型有時把答案印在終端機就結束，提醒一次後才會用 `reply`。

遇到問題先看 [docs/troubleshooting.md](docs/troubleshooting.md)。

## 文件

- [docs/security.md](docs/security.md)：信任邊界、誰能喚醒 agent、核准、檔案的處理
- [docs/architecture.md](docs/architecture.md)：運作方式與各 CLI 的接法，想改程式或接新的 CLI 時讀
- [docs/troubleshooting.md](docs/troubleshooting.md)：常見問題與紀錄檔
- [CONTRIBUTING.md](CONTRIBUTING.md)：開發、測試與發版
- [CHANGELOG.md](CHANGELOG.md)：版本紀錄

## 授權

[Apache License 2.0](LICENSE)
