# CLI 指令與相容性

從要工作的專案目錄執行。單獨執行啟動指令會產生新的助理代號。要回到原來的私訊，請在同一目錄用同一個 CLI 加上 `--continue`，或依下面的範例指定對話。

| 助理 | 開始新的工作 | 接續這個目錄的上一次工作 | 指定對話 ID |
|---|---|---|---|
| Claude Code | `agcrew claude` | `agcrew claude --continue` | `agcrew claude --resume <id>` |
| Codex CLI | `agcrew codex` | `agcrew codex --continue` | `agcrew codex resume <id>` |
| Grok Build | `agcrew grok` | `agcrew grok --continue` | `agcrew grok --resume <id>` |
| opencode | `agcrew opencode` | `agcrew opencode --continue` | `agcrew opencode --session <id>` |
| Antigravity CLI | `agcrew agy` | `agcrew agy --continue` | `agcrew agy --conversation <id>` |

請將 `<id>` 換成 CLI 的對話 ID。opencode 在結束時會印出 `ses_…` 開頭的 ID。Antigravity CLI 只能接續由 `agcrew agy` 啟動的對話。Grok 和 opencode 等工具可以用 `-m` 選模型，例如 `agcrew opencode -m provider/model`。

Grok 的 `--continue`、`--resume` 可縮寫為 `-c`、`-r`。opencode 用 `-c`、`-s`。Antigravity CLI 用 `-c` 接續，或用 `--resume`、`-r` 指定 ID。

CLI 的版本與先決條件列在[安裝需求](setup.md#需求)。

## 管理指令

| 指令 | 用途 |
|---|---|
| `agcrew login [--server <URL>]` | 儲存 token |
| `agcrew status` | 顯示伺服器、token 狀態、工作名稱與版本 |
| `agcrew update` | 升級到最新版本 |
| `agcrew version` | 顯示版本 |

Grok 與 opencode 只支援互動式介面：`grok -p` 這類單次執行、`--fork-session`／`--fork` 會被拒絕。Grok 的 `--leader-socket`、opencode 的 `--port`、`--password`、`--server`、`--standalone` 由 agentcrew 自己管理，不能指定。Antigravity CLI 也一樣只支援互動式介面：`-p`／`--print`、`--input-format`、`--output-format`、`--remote-agent` 與 `agy mcp` 這類子指令會被拒絕（子指令請直接用 `agy` 執行），`--log-file` 由 agentcrew 自己管理。

### agent 的代號

代號是 `<工作名稱>-<6 碼>`，由伺服器指派、全站唯一。工作名稱取自目前目錄所在的 git repo 名稱（不在 repo 裡就用目錄名稱），可以用 `AGENTCREW_WORK_NAME` 指定。

## 各 CLI 的差別

只有 Claude Code 有 channel，可以讓外部訊息直接進到 session。Codex、Grok、opencode 的終端機介面都是某個伺服器的用戶端，所以 `agcrew codex|grok|opencode` 會自己起那個伺服器、讓終端機介面連上去，再以第二個用戶端連同一個伺服器：收到聊天訊息時，在你眼前那個對話送出一則使用者訊息，就像有人替你打了字。`agcrew agy` 做的也是同一件事。

| | Claude Code | Codex | Grok Build | opencode | Antigravity CLI |
|---|---|---|---|---|---|
| agent 忙碌時收到訊息 | 排到下一輪 | 併入正在跑的那一輪 | 排到下一輪 | 排到下一輪 | 排到下一輪 |
| 轉到聊天室的核准 | Claude Code 詢問的核准 | 執行指令、修改檔案 | 全部 | 全部 | 權限詢問：執行指令、工作區外的檔案、MCP 工具等 |
| CLI 自己的選擇題 | 不出現在終端機，助理改用 `ask_owner` 問你 | 轉到私訊，你的答案交回 Codex | 轉到私訊，你的答案交回 Grok | 轉到私訊，你的答案交回 opencode | 轉到私訊，你的答案交回 Antigravity CLI |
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

## 已知限制

- Claude Code 的 channel 是 research preview：只能用在互動式 session，每次啟動要確認一次。
- Claude Code 不回報 channel 事件是否送達。啟動後 agentcrew 會等它就緒才送出積壓的訊息；若它在那之後丟掉事件，agentcrew 無從得知。
- Codex 只轉送「執行指令」與「修改檔案」的核准；權限提升、MCP 的詢問等其他請求只在終端機上。
- Antigravity CLI 只轉送權限詢問（執行指令、讀寫工作區外的檔案、MCP 工具等）與 agent 向你提的選擇題；MCP server 要你填的表單、子 agent 的核准只在終端機上。
- CLI 自己的選擇題：用 `agcrew claude` 開的 session 裡，Claude Code 內建的選擇題不會出現在終端機，助理會改在聊天室問你。Codex 的模型只在規劃模式使用提問工具，標成機密的題目不轉送。opencode 2.x 只轉送模型提問的表單，而且每一欄都要是文字或選項；其他表單留在終端機。
- Antigravity CLI 只能接續用 `agcrew agy` 啟動過的對話；其他對話的 agent 用不了 agentcrew 的工具，所以直接拒絕。
- Antigravity CLI 改版後，agentcrew 可能要跟著調整；實測過的版本見[安裝需求](setup.md#需求)。
- 模型要自己呼叫 `reply` 才回得到聊天室。較小的本地模型有時把答案印在終端機就結束，提醒一次後才會用 `reply`。

遇到問題先看 [docs/troubleshooting.md](troubleshooting.md)。
