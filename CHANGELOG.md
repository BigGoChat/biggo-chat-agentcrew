# Changelog

這個專案的重要變更記在這裡。格式依循 [Keep a Changelog](https://keepachangelog.com/zh-TW/1.1.0/)，版本號依循 [Semantic Versioning](https://semver.org/lang/zh-TW/)。

## [Unreleased]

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

[Unreleased]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/BigGoChat/biggo-chat-agentcrew/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/BigGoChat/biggo-chat-agentcrew/releases/tag/v0.1.0
