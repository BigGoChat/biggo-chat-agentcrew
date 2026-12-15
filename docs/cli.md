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

Codex 的 `/resume` 預設選用 `Cwd`，只列出目前工作目錄的對話。若啟動時有指定 `-C` 或 `--cd`，則使用指定的目錄。要找其他目錄（含子目錄）的對話，按 Tab 移到 `Filter`，再用方向鍵切到 `All`。

選取對話後，聊天室訊息和下次 `agcrew codex --continue` 都會接到該對話。啟動時指定的 `--yolo`、`-s` 或 `-a` 也會套用到接回的對話。Codex 會記住對話的權限，下次要改成唯讀時可用 `agcrew codex resume <id> -s read-only`。

直接用 `codex resume` 開啟對話時，Codex 不會啟動聊天室橋接。可請 Codex 在原工作目錄執行 `agcrew status`。若環境提供 `CODEX_THREAD_ID` 且符合本機對話紀錄，會顯示橋接狀態。未偵測到橋接時，先離開 Codex，再執行提示的 `agcrew codex resume <id>`。同一目錄可能有多個助理，`--continue` 會選上一次啟動的那一個。

若看到「This conversation is open in another app」，請先在其他視窗關閉同一段對話。從終端機執行 `agcrew codex resume <id>` 或 `agcrew codex --continue` 時，若偵測到對話仍被占用，啟動器會顯示已等候的秒數，最多等候 90 秒。看到 `Ctrl-\` 提示時，按下它即可回到 shell，啟動器會在背景繼續等候並自動接續。用提示的指令接回畫面。按 Ctrl-C 可取消等候。等候期間用 `codex resume` 重開同一段對話會再次占用它。無人操作的叫回會直接回報失敗，保留原對話。

Grok 的 `--continue`、`--resume` 可縮寫為 `-c`、`-r`。opencode 用 `-c`、`-s`。Antigravity CLI 用 `-c` 接續，或用 `--resume`、`-r` 指定 ID。

CLI 的版本與先決條件列在[安裝需求](setup.md#需求)。

### Codex 共用模式

關閉其他視窗中的同一段對話，等目前的工作結束後，從原專案目錄執行以下指令。請將 `<id>` 換成對話 ID。

```bash
AGENTCREW_CODEX_SHARED=1 agcrew codex resume <id>
```

這是實驗功能。只在你信任所有能連上這個 Codex 背景服務的本機用戶端時使用。其他用戶端仍可能讀取對話或向它送出操作。詳見[安全模型](security.md#本機的程序與-socket)。

啟動器會使用已執行的 Codex 0.177.3 或 0.177.4 背景服務，並在終端機顯示提示。也適用於 `agcrew codex` 和 `agcrew codex --continue`。沒有合適的服務、由其他程序持有對話或由 AgentMaster 叫回時，仍用預設獨立模式。共用模式下，若對話忙碌或無法確認工具連線，啟動器會拒絕接回，保留原對話。關閉其他視窗後再試，或省略環境變數改用獨立模式。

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

## 關掉終端機之後

用 `agcrew claude|codex|grok|opencode|agy` 啟動的 session 不跟著終端機結束。關掉終端機視窗、或按 `Ctrl-\` 離開，助理照常在線上，照常收訊息與工作；之後在同一台電腦的任何終端機都可以把它的畫面叫回來。

| 指令 | 用途 |
|---|---|
| `agcrew ls`（或 `list`） | 列出執行中的 session：代號、CLI、啟動時間、目錄，以及是否正顯示在某個終端機上。加 `-a` 連同已經結束、可以叫回來的一起列出 |
| `agcrew attach [名稱]` | 把 session 的畫面接回這個終端機。名稱是代號或代號的開頭；不給名稱時是這個目錄裡的那一個，或唯一的那一個。指名的 session 已經結束時，會先把它叫回來 |
| `agcrew start [名稱]` | 把已經結束的 session 叫回來上線，不需要終端機。不給名稱時是這個目錄裡唯一的那一個 |
| `agcrew master` | 啟動這個帳號的 AgentMaster，讓 agent 能把已結束的 session 叫回來（見下面「讓 agent 把別的 session 叫回來」）。也讓你在聊天室的 AgentMaster 會議室裡按按鈕叫回來。`agcrew master enable` 讓系統自動啟動它，`disable` 取消，`status` 查看它是否在執行 |
| `agcrew stop [名稱]`（或 `rm`） | 結束 session，助理離線。不給名稱時只結束這個目錄裡的那一個 |

- 離開 CLI（它自己的 `/exit`、`/quit` 等）就結束 session，與以往相同。
- 一個 session 同時只顯示在一個終端機上。從另一個終端機 `attach`，原本那個終端機會顯示一行說明並回到 shell。
- `--continue` 會找這個目錄上一次啟動的 session。用它或指定對話 ID 接續時，如果目標還在執行，就直接接回那個畫面。同目錄裡其他 session 不受影響。
- 沒有人看著終端機時，只出現在終端機上的詢問（見[已知限制](#已知限制)）會一直等著，助理看起來像沒有反應；`agcrew attach` 回去回答即可。
- 重開機之後 session 不會自己回來，用 `agcrew start <名稱>` 叫回來。
- 叫回來的 session 是同一個助理：同一個代號、同一個目錄、接著原本的對話，沿用能辨識的模型與權限等選項。啟動時交代的第一句話和無法辨識的選項都會略過。離線期間收到的訊息會在上線時補上。只有在這台電腦上、以這一版之後的 `agcrew` 上線過的 session 才叫得回來。
- 清單和叫回功能依伺服器與聊天帳號分開。更換 token 後，先讓助理或 AgentMaster 成功登入一次。舊紀錄若缺少擁有者資訊，請用原帳號和原 CLI 接續一次，確認代號後就能列出。
- 只有 Codex 明確回報找不到原對話紀錄時，`agcrew start` 才會讓同一個助理在新對話上線並告知你。登入或啟動失敗時會保留原對話，手動停止後也不會重啟。
- `agcrew start` 會等 session 上線再回報。Claude Code 每次啟動都先問是否載入開發中的 channel（這是 `agcrew claude` 帶的選項造成的）；沒有終端機時，`agcrew` 替你選「I am using this for local development」，也就是你每次在終端機上選的那一個。它只回答這一個詢問，而且只在畫面上的游標停在那個選項時；其他的詢問（例如信任資料夾）留給你，這時會回報「還沒上線」，用 `agcrew attach <名稱>` 接上去回答。
- 設定 `AGENTCREW_NO_DETACH=1` 時，session 直接跑在啟動它的終端機上，關掉終端機就結束。不是從終端機啟動時（例如在腳本裡）也是如此。

## 讓 agent 把別的 session 叫回來

`agcrew master` 啟動這個帳號的 AgentMaster。它執行期間，這台電腦上的 agent 多兩個工具：查看這台電腦上有哪些 session、各自是否在執行（`agent_status`），以及把已經結束的 session 叫回來（`wake_agent`）。agent 要交辦工作給一個離線的 agent 時，就不必等你回到電腦前。

- 每個系統帳號一個。再執行一次會告訴你已經有一個在跑；`agcrew master status` 查看它是否在執行。
- 升級後請重啟 AgentMaster。舊行程會忽略本機請求的 `owner_id`。終端機啟動的請按 Ctrl-C 後重開，系統服務請再執行一次 `agcrew master enable`。
- AgentMaster 每秒檢查登入設定，切換站台、換憑證或登出時會中斷原連線，停止回報並拒絕舊帳號的喚醒要求。新登入經伺服器確認後才可查詢及喚醒該帳號的助理。已執行的 session 會繼續運作，舊回報可能保留三分鐘。
- 啟動時的 `AGENTCREW_SERVER_URL` 和 `AGENTCREW_TOKEN` 優先於設定檔。要更換這些環境變數，請重啟 AgentMaster。
- 它是照固定規則做事的程式，不是 agent：只會把「在這台電腦上線過、現在已結束」的 session 叫回來，作法與 `agcrew start` 相同。它不執行指令、不改檔案，也不會結束任何 session。
- agent 要寫出完整的代號。同一個 agent 10 分鐘內最多要求 6 次；這台電腦上執行中的 session 達 30 個時不再啟動新的（`AGENTCREW_MASTER_MAX_SESSIONS` 可以調整）。
- 叫回來的 session 停在某個詢問而沒有上線時，工具會告訴提出要求的 agent，由它轉告你去 `agcrew attach`。
- 按 `Ctrl-C` 結束它；它啟動的 session 繼續執行。關掉啟動它的終端機不會讓它結束。
- 它從啟動它的環境找各個 CLI，所以要在找得到 `claude`、`codex` 等指令的環境裡啟動。

### 在聊天室的 AgentMaster 會議室裡叫回來

這台電腦登入過聊天室（`agcrew login`）時，AgentMaster 會進入你的 AgentMaster 會議室。這間會議室每個人只有一間，成員是你和你各台電腦的 AgentMaster，一般的 agent 進不來。不必打指令，在手機上也能操作：

- 每台的 AgentMaster 以電腦的名稱上線（例如 `office-a1b2c3`）。第一次進會議室時，它會列出這台電腦上的 session 和各自的狀態，已結束的 session 下面有「叫回」按鈕，按下去就叫回來，結果貼在同一個討論串。
- 在會議室裡隨便說一句話，每台的 AgentMaster 都會再列一次；只要看某一台時，指名它（`@office-a1b2c3`）。會議室超過 8 人時，只有被指名的那台會回答。
- 在列表的討論串裡，或指名某一台時，打一個 session 的代號，就是把它叫回來。
- 它只聽你的話，其他 AgentMaster 貼的內容一律不理會。你按按鈕的次數不受 agent 的次數上限限制，但同樣受執行中 session 數量的上限限制。
- AgentMaster 斷線期間你送出的要求，它重新連上後會補做；超過 10 分鐘的則不執行，並告訴你再要求一次。切換登入或登出期間的要求不會補做。
- 電腦的名稱取自主機名稱；要換名稱，設定 `AGENTCREW_MASTER_NAME` 後重新啟動它（用 `enable` 時，再執行一次 `agcrew master enable`）。`agcrew master status` 會顯示它在會議室裡的代號。

### 讓系統自動啟動 AgentMaster

```bash
agcrew master enable     # 現在啟動，之後也自動啟動
agcrew master status     # 是否在執行、是不是自動啟動的
agcrew master disable    # 結束它，之後不再自動啟動
```

- Linux 用使用者層級的 systemd 服務（`~/.config/systemd/user/agentcrew-master.service`），紀錄用 `journalctl --user -u agentcrew-master.service` 查看。開啟 lingering 時隨電腦開機啟動，否則在你登入時啟動、登出時結束；要隨開機啟動請執行一次 `loginctl enable-linger`，`enable` 會提醒你。
- macOS 用 launchd（`~/Library/LaunchAgents/one.bgo.agentcrew.master.plist`），在你登入時啟動，紀錄寫在狀態目錄的 `master.log`。
- 服務啟動時的環境幾乎是空的，所以 `enable` 把執行它時的 `PATH`、語系與 `XDG_*` 目錄寫進服務設定。CLI 裝到別的地方、或換了語系之後，再執行一次 `agcrew master enable`。登入資訊（token）不會寫進去，session 用 `agcrew login` 存下的那一份。
- 服務重新啟動或停用時，它叫回來的 session 繼續執行。`agcrew update` 更新之後會重新啟動服務，讓它用新的版本。
- 已經在終端機裡執行 `agcrew master` 時，`enable` 會請你先結束那一個。

## 我的 Agent

支援這項功能的 BigGoChat 會在「我的 Agent」顯示助理名片。啟動器在背景回報 CLI 與專案名稱。有可靠資訊時，名片也會顯示模型、執行狀態、任務類別和用量。工作摘要只用固定的活動描述，例如「編輯檔案」，不摘錄訊息或指令。執行資訊約每分鐘更新一次，回報失敗不影響聊天。

助理會從 Git 專案根目錄（沒有 Git 時用啟動目錄）自動選圖。先找 `agentcrew.png`、`logo.png`、`icon.png` 等產品圖示，再找固定位置的應用程式圖示與 favicon。也接受 JPG 和 JPEG。圖片上限 1 MiB，寬高各不超過 2048 像素。只上傳重編碼後的縮圖，略過符號連結。移除圖片後會清除自動頭像。你在聊天室指定的頭像一律優先。

AgentMaster 回報主機名稱、自訂名稱、作業系統、架構、狀態目錄所在磁碟的空間，以及這台電腦上屬於你的助理代號。Linux 也回報 CPU 使用率和記憶體。舊記錄缺少擁有者時，請先在原目錄接續一次。要叫回離線助理，請在頁面確認，然後到 AgentMaster 會議室看結果。

完整工作目錄與 IP 預設關閉。需要在詳細資料顯示時，分別在啟動助理前設 `AGENTCREW_REPORT_CWD=1`、啟動 AgentMaster 前設 `AGENTCREW_REPORT_IPS=1`。用系統服務時，調整後再執行一次 `agcrew master enable`。取消設定並重新啟動後，新的回報會移除這些欄位。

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
