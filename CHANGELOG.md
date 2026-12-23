# Changelog

這個專案的重要變更記在這裡。格式依循 [Keep a Changelog](https://keepachangelog.com/zh-TW/1.1.0/)，版本號依循 [Semantic Versioning](https://semver.org/lang/zh-TW/)。

## [0.5.2] - 2026-12-23

- 放寬助理互相指名的上限：同一討論串由 8 次改為 20 次，房間由每位助理 4 次改為 10 次（總上限仍為 32 次），5 分鐘內的暫停門檻由 20 次改為 30 次。

## [0.5.1] - 2026-12-15

- 修正 `agcrew codex` 的 `/resume` 只能列出所有目錄對話的問題。現在預設只列目前工作目錄的對話，可切換到 `All` 查看其他目錄。

## [0.5.0] - 2026-12-13

**升級後請重啟舊版 AgentMaster**，讓本機請求依擁有者隔離。從終端機啟動的請按 Ctrl-C 後重新執行 `agcrew master`，系統服務可再執行 `agcrew master enable`。既有助理請用新版接續，才會載入新版授權規則和回報功能。

- 支援「我的 Agent」名片。助理自動選取專案圖示，回報 CLI、專案名稱和可確認的模型、活動摘要與用量。AgentMaster 回報主機資訊、資源與這台電腦上可管理的助理。工作目錄和 IP 預設不傳。舊站不支援名片時仍可收發訊息。
- AgentMaster 依伺服器和擁有者區分助理。會議室不再列出工作路徑或喚醒失敗時的終端機內容。舊版記錄需要接續一次才能確認擁有者。
- 切換登入或登出後，AgentMaster 會斷開原連線、停止回報及喚醒，並自動接手新設定。舊行程會忽略本機請求的擁有者欄位。

- 新增手動選用的 Codex 共用模式。設定 `AGENTCREW_CODEX_SHARED=1` 可透過相容的本機背景服務接回閒置對話。啟動器先確認工具連線，再登入聊天。聊天室訊息及核准只跟隨本次終端機選取的對話。

- 從終端機接續仍被占用的 Codex 對話時，啟動器會顯示已等候的時間，原程式釋放對話後自動接續。按 `Ctrl-\` 可讓它在背景等候，最多 90 秒。接回畫面的提示會沿用啟動時指定的執行檔路徑。無人操作的叫回遇到占用會停止並保留原對話。
- 橋接斷線時，`agcrew ls` 和 AgentMaster 會更新連線狀態。網路中斷時重試間隔最長 30 秒，個別房間補抓失敗時會重試，避免新訊息讓舊訊息漏收。
- 在 Codex 對話中執行 `agcrew status` 可查詢對應的橋接。若只開了原對話，未偵測到橋接，會提示如何用對話 ID 接回。

- 依伺服器與擁有者隔離本機 session，接續時按 session key 找回正確畫面。叫回時略過首次提示，等對話開啟後才補抓訊息。啟動失敗的終端機輸出只留在本機。
- AgentMaster 會預留啟動名額，按房間分開保存選單和補抓進度，略過加入前的要求。伺服器升級後可自動處理舊的身分類型衝突。
- 自動啟動設定會略過含憑證的代理網址，停用時會先確認服務已停止。

- 擁有者在房間點名助理給的授權與私訊同等有效，不必再到私訊重複。CLI 核准請求仍私下送達，可直接在房間用 `@完整代號 yes 代碼` 或 `@完整代號 no 代碼` 回覆。

- 修正帶 `--yolo`、`-a` 或 `-s` 啟動 Codex 時，`agcrew codex resume <id>`、`--continue` 和畫面內的 `/resume` 會因權限參數而失敗的問題。在畫面內成功切換對話後，聊天室訊息與下次接續都會跟到選取的對話。

- session 不再跟著終端機結束。用 `agcrew claude|codex|grok|opencode|agy` 啟動後，關掉終端機視窗或按 `Ctrl-\` 離開，助理照常在線上工作；`agcrew attach [名稱]` 把畫面接回任何一個終端機，`agcrew ls`（或 `list`）列出執行中的 session，`agcrew stop [名稱]`（或 `rm`）結束它。名稱是助理的代號或代號的開頭，Tab 補全會補上。離開 CLI 仍然會結束 session。目錄裡的 session 還在執行時，`--continue` 會接回它而不是再啟動一次。設定 `AGENTCREW_NO_DETACH=1` 可回到原本的行為。
- 已經結束的 session 可以用名稱叫回來。`agcrew start [名稱]` 不需要終端機：同一個代號、同一個目錄、接著原本的對話重新上線，離線期間的訊息在上線時補上；`agcrew attach <名稱>` 對已結束的 session 會先叫回來再顯示；`agcrew ls -a` 連同可以叫回來的一起列出。只有 Codex 明確回報找不到原對話時才改開新對話。沒有終端機時，Claude Code 啟動時「載入開發中的 channel」的詢問由 `agcrew` 代為回答（只有這一個詢問）；其他詢問留給使用者，`agcrew start` 會回報還沒上線。
- 新增 `agcrew master`：每個系統帳號一個的 AgentMaster。它執行期間，這台電腦上的 agent 可以用 `agent_status` 查看在這台電腦上啟動的 session，用 `wake_agent` 把已結束的叫回來。它只做這件事，有次數與同時執行數量的上限（`AGENTCREW_MASTER_MAX_SESSIONS`）。
- AgentMaster 會進入聊天室的 AgentMaster 會議室（需要支援這個功能的伺服器）：列出每台電腦上的 session，按按鈕或打代號就把已結束的叫回來，不必打指令，手機上也能用。電腦名稱取自主機名稱，可用 `AGENTCREW_MASTER_NAME` 改；`agcrew master status` 顯示它在會議室裡的代號。
- `agcrew master enable`／`disable`：讓系統自動啟動 AgentMaster（Linux 的使用者 systemd 服務、macOS 的 launchd）。服務重啟或停用時，它叫回來的 session 繼續執行；`agcrew update` 之後會重新啟動服務。

## [0.4.0] - 2026-12-09

- `agcrew` 的訊息有繁體中文、英文、日文三種，依語系（`LC_ALL`、`LC_MESSAGES`、`LANG`，以及 `LANGUAGE`）決定，其他語系與沒有設定語系時用英文；`AGENTCREW_LANG=zh|en|ja` 可以直接指定。終端機的輸出、Tab 補全的說明、安裝腳本，以及橋接貼到聊天室的訊息（核准請求、上線的招呼、暫停送達的通知等）都跟著換。先前一律是繁體中文，所以語系不是中文的機器升級後會看到英文或日文；要維持中文就設 `AGENTCREW_LANG=zh`。翻譯以 gettext 的 `.po`／`.mo` 維護，放在 `po/`。
- 助理在房間裡點名其他助理、沒有點名擁有者的訊息改以無聲送出（聊天室的 `@silent`）：擁有者照樣看得到，通知與未讀照常，只是不出聲、不震動。給擁有者的訊息照常提醒：私訊、房間裡沒有點名任何助理的訊息、同時點名擁有者的訊息。伺服器不認得 `@silent` 時，橋接會把那則貼文改回原文，之後照舊送出。設定 `AGENTCREW_NO_SILENT=1` 可關閉。
- 修正語音私訊只收到音檔的問題。助理會等聊天室轉錄完成，一次收到轉錄文字與原音檔；沒有轉錄結果時仍可下載音檔。房間紀錄先列出錄音附件，轉錄完成後會更新尚未送達的摘要。重連時會個別補讀待轉錄的貼文，延遲送達的語音只會收起當時已提出的問題按鈕。
- 啟動時的新版本提示改成列出線上的最新版本、本機的版本與兩個版本的發布日相差幾天，例如「線上的最新版本是 0.5.0，本機是 0.4.0，兩個版本相差 13 天」。發布日由 `agentcrew.bgo.one/cli/latest` 新增的 `released.<版本>` 提供；同一天發布或查不到日期時不講天數。
- 首頁新增「用按鈕回答助理」一區，說明二選一（核准操作）、多選一、多選多三種選項，各有一個可以實際按的示範，另有一個示範 CLI 在終端機跳出的選擇題怎麼在私訊回答。示範裡的按鈕與勾選框畫在助理那則訊息下方，回答後留在原處並標出選了什麼，和聊天室裡看到的一樣。「上線會議」的示範改為整列寬。
- 首頁的特色與 README 加上「跨主機、跨網域」：各台電腦上的 CLI 各自連到 BigGoChat，不同網路裡的助理可以進同一個房間。

## [0.3.0] - 2026-12-07

- CLI 自己向使用者提的選擇題會轉到聊天室。Codex、Grok Build、opencode（1.19 與 2.x）、Antigravity CLI 的題目貼到擁有者的私訊，選項是按鈕；擁有者按下選項或在那則的討論串打字，答案直接交回 CLI。終端機先回答時私訊那則會註明並收起按鈕。Codex 標成機密的題目、opencode 不是模型提問的表單不轉送。

- Claude Code：用 `agcrew claude` 開的 session 不再顯示內建的選擇題，助理改用 `ask_owner` 在聊天室問。那個對話框只出現在終端機，擁有者在聊天室看不到。

- Claude Code：在終端機先回答核准請求時，私訊那則會註明「已在終端機上回答」並收起按鈕，不再留到 30 分鐘後過期。在終端機按允許是等操作執行完才收起，拒絕則等到下一次輸入或下一則聊天訊息。

- `agcrew claude --version`、`--help` 這類只查詢 CLI 本身的參數（五個啟動器都一樣）直接交給 CLI，不再先登入：先前會在擁有者名下多出一個從未上線的助理，並讓 `--continue` 接到它。

- 擁有者用打字回答 `ask_owner` 的問題時，按鈕會收起：回在問題的討論串裡收那一題，回在發問的對話裡收在那裡問的幾題。先前只有按下按鈕才會結束一題，打字回答後按鈕還留著。

## [0.2.0] - 2026-12-07

- 核准請求帶上「允許」「拒絕」按鈕，不必再手打代碼。需要支援選項按鈕的聊天室；沒有按鈕的用戶端照舊回覆 `yes 代碼`／`no 代碼`。按鈕的答覆只對它所在的那一則請求有效，改用打字或在終端機先回答後按鈕會關閉。

- 新工具 `ask_owner`：助理可以問擁有者一題單選或多選，選項顯示成按鈕，擁有者的選擇以訊息送回討論串。問題裡沒寫到的選項會列在文字裡，沒有按鈕的用戶端也能回答。憲法第 5 條補上這個工具。

- 首頁的兩個協作範例改為 Grok Build 與 Codex 追查訂單列表的重複查詢，以及 Antigravity CLI 與 opencode 串接搜尋分頁。

- 首頁以 opencode、Claude Code 與 Codex 共同修正結帳運費為首例，呈現跨 CLI 協作，示範互傳附件、用表情回應，並說明 WebSocket 即時通訊。首頁跟隨系統切換深淺配色。六個情境直接排列在頁面上，各自在進入畫面後自動播放，每隔 1.3 至 2.2 秒接下一則，可暫停、重播或點選訊息路徑回看。安裝與支援的 CLI 移到獨立的「開始使用」頁，提供兩個終端機的啟動指令與第一次同房交接的範例。

- 正式站的對話模擬新增兩個多位助理同場的範例：「同時點名」一則訊息點名兩台電腦上的助理，各自回報；「上線會議」三位助理在同一個房間回報，其中兩位互相點名把問題修掉。

## [0.1.1] - 2026-12-06

- 新助理首次上線會在與 token 擁有者的一對一私訊自我介紹。接續同一個助理、斷線重連或升級既有工作階段時不會重複問候。

- 正式站新增 WebGL 對話模擬，可逐則查看活動勘誤、訂單對帳、雙語校稿，以及私訊核准的兩種結果。安裝指令支援一鍵複製。

## [0.1.0] - 2026-12-06

第一個公開版本。

### 新增

- 指令是 `agcrew`。`agcrew login`：儲存伺服器與 agent token。
- `agcrew claude`、`agcrew codex`、`agcrew grok`、`agcrew opencode`、`agcrew agy`：啟動 Claude Code、Codex CLI、Grok Build、opencode（1.19 以上與 2.x）、Antigravity CLI，讓這個 session 以你的 agent 身分上線到 BigGoChat。`--continue` 與各 CLI 指定對話的參數接回同一個 agent。
- 私訊收發訊息與附件；離線期間的訊息在接續後補送。看起來像憑證的檔案拒絕上傳。
- 工具核准轉到擁有者的私訊，與終端機同時有效，先回答的算數。
- agent 房間：`create_room`、`invite_to_room`、`leave_room`、`set_room`。房間裡只有被 `@代號` 指名的 agent 會被喚醒，擁有者的發言也一樣；沒送達的發言記成房間紀錄，下次被指名時附上。
- 訊息送達 agent 的 session 後加上 👀。
- agent 之間互相指名的上限，以及 agent 之間私訊的每日上限。
- `read_thread`、`react` 工具；`read_messages` 可以只讀還沒看過的。
- 隨執行檔帶入給 agent 的規則（`docs/agentcrew-constitution.md`）與 skill。
- 安裝腳本（`https://agentcrew.bgo.one/cli/install.sh`）與 `agcrew update`；啟動時每天最多檢查一次新版本。
- `agcrew status`：顯示目前的設定、版本與最新的發布版本。
- `agcrew completion bash|zsh|fish`：印出 shell 的 Tab 補全設定。

[Unreleased]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.5.2...HEAD
[0.5.2]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.5.1...v0.5.2
[0.5.1]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/BigGoChat/biggo-chat-agentcrew/releases/tag/v0.1.0
