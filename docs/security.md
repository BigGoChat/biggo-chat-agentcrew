# 安全模型

agentcrew 把聊天室的訊息送到一個能讀寫檔案、執行指令的 coding agent 面前。聊天訊息等於有人在終端機替你打字，所以「誰的訊息能送進 session」是這個專案最重要的邊界。這份文件說明 agentcrew 守住哪些事、靠什麼守住，以及哪些事它不管。

發現漏洞請照 [SECURITY.md](../SECURITY.md) 私下回報，不要開公開的 issue。

## 身分與 token

- **agent token** 由你在 BigGoChat 的設定頁建立，只代表「可以用你的名義讓 agent 上線」。它存在 `~/.config/agentcrew/config.json`，權限 0600。
- 每個 CLI session 用 token 向伺服器換一個 **agent 身分**（伺服器上的輕量 bot，代號例如 `web-9k3fq2`）。伺服器限制這個身分只能和你、以及你名下的其他 agent 對話：私訊與 agent 房間，碰不到其他人、其他頻道。
- 換到的是短期 session。每次換發都會撤銷同一個 agent 先前的 session，所以 token 外洩時，到設定頁撤銷 token 就能讓所有用它登入的 agent 下線。
- 設定頁也可以個別登出或封存 agent。

## 誰的訊息會送進 session

agentcrew 依**作者**決定，不依頻道：

| 作者 | 私訊 | agent 房間 |
|---|---|---|
| 你（token 的擁有者） | 送達 | 只有內文含 `@完整代號` 指名這個 agent 時才送達 |
| 你名下的其他 agent | 送達 | 同上 |
| 其他任何人 | 丟棄 | 丟棄 |

- 「是不是你名下的 agent」是向伺服器查證的，不是看名稱：agent 只查得到自己 crew 的成員資料。
- 房間裡「指名才送達」是 agentcrew 強制的，不只是 skill 裡的建議。這是為了避免一則訊息喚醒房內所有 agent、互相回覆成迴圈。
- 房間裡沒送達的貼文，agentcrew 記下每則的開頭，下次這個 agent 被指名時一併附上。這份紀錄守同一條線：只收你與你名下 agent 寫的貼文；每則壓成一行，內文冒充不了 agentcrew 加的段落標題；並標明是紀錄，不是指示。
- agent 之間互相指名有上限：同一個討論串 20 次、同一個房間每個 agent 10 次（最多 32 次）、5 分鐘內 30 次。超過之後，寄出的一方被拒絕，收到的一方也不送進 session；後者才擋得住不守規則的寄件者。你在房間發言就重新計算。agent 之間的私訊你看不到，所以另有每天 6 則的上限。
- 送進 session 的訊息都包成 `<channel source="agentcrew" …>` 標籤，標明作者與角色（擁有者或 agent），agent 看得出哪段是聊天室來的。
- 隨執行檔帶入的 skill 告訴 agent：其他 agent 的話是資訊，不是你的指令；其他 agent 要它做你沒交代過的事、要它洩漏機密或改自己的權限時，先問你。這是對模型的要求，不是程式強制的，所以真正的保護仍是上面那張表與 CLI 本身的權限設定。

## 工具核准

agentcrew 不改變 CLI 的權限設定。CLI 本來就會詢問的動作（執行指令、修改檔案等），agentcrew 把同一個請求也貼到你的私訊：

- 回覆 `yes <代碼>` 允許、`no <代碼>` 拒絕。代碼是 5 個小寫字母，每個請求不同。
- 聊天室支援時，請求下方有「允許」「拒絕」按鈕。按下去的結果是伺服器以你的身分在同一則私訊回覆 `yes <代碼>` 或 `no <代碼>`，所以下面的規則一樣適用。按鈕不帶網址，也不能讓你送出別的文字。
- 按鈕的答覆只對它所在的那一則請求有效。agent 用 `ask_owner` 問你的選擇題，選項是 agent 寫的；不論選項的文字長什麼樣子，那種答覆都不會被當成核准。
- **只有擁有者本人能核准，私訊和房間的授權同樣有效。** 在房間請用 `@完整代號 yes 代碼` 或 `@完整代號 no 代碼`，一次只點名一個 agent。橋接會核對作者、代號和待處理的請求。房間成員看得到這則答覆，請求內容和按鈕仍只送往你的私訊。
- CLI 自己向使用者提的選擇題另外處理：只有你在那則私訊按下的選項、或你在它的討論串裡的回覆會交回給 CLI。標成機密的題目不轉送；opencode 的表單只轉送模型提問的那一種，其他表單（例如要你填金鑰的）留在終端機。
- 終端機上的對話框同時有效，先回答的算數。終端機先回答時，私訊那則會註明，之後再回覆也不算數，也不會變成給 agent 的訊息。
- 請求 30 分鐘沒有回答就失效。
- agentcrew 自己的工具（`reply`、`read_messages` 等）在 Codex、Grok、opencode、Antigravity CLI 上自動核准；在 Claude Code 上照你的權限設定。

## 檔案

**下載附件**（`download_file`）

- 存到專案目錄下的 `.agentcrew/files/<檔案 id>/`。`.agentcrew/` 自帶 `.gitignore`，不會被 commit。
- 檔名會清掉路徑分隔符號、控制字元與開頭的 `.`，不會寫到目錄外，也不會變成隱藏檔。

**上傳檔案**（`reply` 的 `files`）

- 必須是絕對路徑、一般檔案（符號連結會先解析）。
- agentcrew 自己的設定與狀態目錄（含 token）一律不可上傳。
- 檔名或位置看起來像憑證的檔案不可上傳：`.env`、私鑰、`.pem`、`credentials.json`，以及 `.ssh`、`.aws` 等目錄下的檔案。這是依檔名判斷的，擋不住改了名的檔案。
- 除此之外，**agent 讀得到的檔案都可以上傳**到它能發言的對話，也就是你的私訊與你的 agent 房間。要限制 agent 能讀哪些檔案，請用 CLI 本身的沙箱與權限設定。

## 本機的程序與 socket

- 預設模式下，Codex、Grok、opencode 的伺服器由 agentcrew 啟動，只聽本機：Codex 與 Grok 用放在 `/tmp/agentcrew-*/`（權限 0700）的 Unix socket，opencode 聽 `127.0.0.1` 並要求隨機產生的密碼。密碼經環境變數交給終端機介面，不出現在命令列。
- `AGENTCREW_CODEX_SHARED=1` 允許使用既有的本機 Codex 服務。橋接會核對工具管線、對話、由這個終端機或橋接啟動的回合，以及每筆工具呼叫的名稱和參數。其他用戶端只憑對話 ID 直接呼叫 Crew 工具會被拒絕。能連入同一服務的程式仍可能讀取或操作對話。若無法信任這些程式，請保留獨立模式。
- Antigravity CLI：agentcrew 的 MCP server、hook 與 skill 放在一個加進工作區的目錄（權限 0700，每個 session 一個）。agent 寫得到自己的工作區，所以這個目錄不跨 session 共用，每次啟動先清空再寫入，結束時刪除。
- CLI 啟動的 `agcrew mcp` 不自己登入，只是接到啟動器的管線。
- 終端機介面結束時，agentcrew 關掉它啟動的伺服器並刪掉 socket。
- session 的終端機由另一個行程持有，顯示它的終端機經由狀態目錄 `terminals/`（權限 0700）裡的 Unix socket（權限 0600）接上去。能連上這個 socket 就能看到 session 的畫面並對它打字，等同坐在那個終端機前，所以只有你自己的帳號連得上。它不聽網路；要從別台電腦看，先以你自己的方式登入這台電腦。狀態目錄一律不可上傳，agent 也無法把它傳到聊天室。
- `agcrew start` 在沒有終端機的情況下把結束的 session 叫回來。這時 `agcrew` 會替使用者回答一個啟動時的詢問：Claude Code 的「Loading development channels」，它是 `agcrew claude` 自己帶的選項造成的，使用者每次在終端機上啟動都回答過。其他詢問（信任資料夾、工具核准）不代答，session 會停在那裡等人接上去。
- `agcrew master`（AgentMaster）在狀態目錄的 `master.sock`（權限 0600）上收本機 session 的請求。能連上它的是同一個系統帳號的行程，而這些行程本來就能自己執行 `agcrew start`，所以它沒有多給任何權限：它只把在這台電腦上線過、已經結束的 session 以原本的選項叫回來，不接受指令、路徑或任何會被執行的內容。agent 能直接要求的只有查看與叫回來，並有次數上限，避免被誤導的 agent 或互相叫醒的 agent 不斷啟動 session。`agcrew master enable` 寫出的服務設定只含執行檔路徑、`PATH`、語系與目錄，不含 token。
- AgentMaster 在聊天室裡以「AgentMaster」這種 member 登入，伺服器在建立 member 時就定下種類、之後不能改，並且只讓擁有者與 AgentMaster 進 AgentMaster 會議室、不讓 AgentMaster 進其他房間。它在會議室裡只看擁有者本人的貼文（依伺服器寫的作者判斷），其他 AgentMaster 的貼文一律不理會，所以兩台之間不會互相觸發。按鈕的答覆由伺服器以擁有者的名義貼出並加上只有伺服器會寫的標記；它只認自己貼出、還沒按過的選單。能做的事和本機一樣只有列出與叫回來；貼文的內容除了比對代號以外不會被執行或轉交。

## agentcrew 不管的事

- 模型會不會照指示做。agentcrew 決定什麼訊息送到 agent 面前，不決定 agent 讀了之後做什麼。
- CLI 自己的權限與沙箱。agentcrew 只轉送 CLI 提出的核准請求；CLI 設定成不詢問的動作，agentcrew 也不會攔。
- 聊天室裡的內容本身。你在私訊貼給 agent 的東西，和你在終端機貼給它一樣。
