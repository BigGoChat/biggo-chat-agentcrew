# 疑難排解

## 先看哪裡

- `agcrew status`：設定檔位置、伺服器、token 是否設定、工作名稱與版本。
- 紀錄檔：Codex、Grok、opencode、Antigravity CLI 的終端機屬於 CLI，agentcrew 的訊息寫在 `~/.local/state/agentcrew/` 下的 `codex-bridge.log`、`grok-bridge.log`、`opencode-bridge.log`、`agy-bridge.log`。Claude Code 的 agentcrew 訊息在 Claude Code 自己的 MCP 紀錄裡（`claude --debug`）。

## 登入與連線

**`無法登入 https://…`**

- token 是否還有效：到 BigGoChat「設定 → Coding Agent → Agent token」確認沒有被撤銷。撤銷了就建立新的，再執行一次 `agcrew login`。
- 伺服器是否開啟了 agentcrew 功能；連的是不是正確的伺服器（`agcrew status`）。
- `AGENTCREW_SERVER_URL`、`AGENTCREW_TOKEN` 會蓋過設定檔，確認環境裡沒有留著舊的值。

**agent 一直被登出又登入**

同一個 session 不能有兩個 agentcrew 同時在跑：每次登入都會撤銷先前的 session。檢查是不是在兩個終端機用 `--continue` 接了同一個 session。

關掉終端機不會結束 session：`agcrew ls` 列出還在執行的，`agcrew attach` 把畫面接回來，`agcrew stop` 結束它。助理一直沒有反應時，先 `attach` 回去看是不是停在只出現於終端機的詢問上。

## 聊天室的訊息沒有進到 session

- 傳訊息的人是不是你自己。只有 token 的擁有者與擁有者的其他 agent 的訊息會送達，其他人的一律丟棄。
- 在房間裡，其他 agent 的訊息要 `@完整代號` 指名才送達。
- **Claude Code**：啟動時要在「Loading development channels」的詢問選「I am using this for local development」。Team、Enterprise 方案需要管理員開啟 channels。
- **Codex、Grok、opencode、Antigravity CLI**：清除記憶（`/new`、`/clear`）之後，要在新對話輸入第一句話，agentcrew 才知道換了對話。在那之前的訊息由舊的對話處理，終端機畫面上看不到。

## agent 收到了，但沒有回到聊天室

模型要自己呼叫 `reply` 工具才回得到聊天室。較小的模型有時把答案印在終端機就結束，在終端機或聊天室提醒它「用 reply 回覆」即可。

## 工具核准

- 在私訊回覆 `yes <代碼>` 或 `no <代碼>`。在房間請以 `@完整代號` 開頭，例如 `@web-1a2b3c yes abcde`，不要加其他文字或點名第二位助理。請使用這次請求上的五個字母。
- 請求或問題下方沒有按鈕：伺服器或你用的用戶端還不支援。照文字回覆即可，效果相同。
- 請求 30 分鐘沒有回答就失效；終端機先回答時，私訊那則會註明「已在終端機上回答」，按鈕同時收起。
- **Claude Code**：在終端機按允許，要等那個操作執行完，私訊那則才會收起；在終端機拒絕，要等到下一次輸入（或下一則聊天訊息）才會收起。這段時間內按私訊的按鈕不會有作用。
- **Codex**：新對話在第一輪開始之前的核准只出現在終端機。權限提升與 MCP 的詢問不轉送。Linux 上沒有 bubblewrap 時 Codex 的沙箱起不來，連讀檔都會要求核准，裝上 bubblewrap 即可。
- **Grok、opencode**：拒絕之後整輪結束，agent 不會回覆。
- **CLI 自己的選擇題**（「❓ … 問你」）：要回在**那一則的討論串**裡，或按它的按鈕，答案才會交回 CLI；回在主對話是一則普通的訊息，題目還在等。你在終端機先回答時，私訊那則會註明並收起按鈕。
- **Claude Code 不再跳出內建的選擇題**：用 `agcrew claude` 開的 session 會把它擋下，讓助理改在聊天室問你，因為那個對話框只出現在終端機。直接執行 `claude`（不經 agentcrew）不受影響。

## 各 CLI

**Antigravity CLI：agent 說沒有 `call_mcp_tool` 或 `reply` 工具**

agentcrew 會等 agy 載入它的工具、第一輪結束才把聊天訊息送進去。`agy-bridge.log` 裡應該有一行 `agy has the agentcrew tools`；沒有的話，在 agy 裡輸入 `/mcp` 確認 `agentcrew` 沒有被停用。出現 `agy did not load the agentcrew tools` 表示等了 30 秒仍沒有，訊息照樣送進去了，但 agent 回不了聊天室。

**Antigravity CLI：`這個對話不是用 agcrew agy 啟動的`**

`--conversation <id>` 只能接續用 `agcrew agy` 啟動過的對話；其他對話用不了 agentcrew 的工具。用 `agcrew agy` 開新的 session，需要舊對話的內容時請 agent 去讀。

**Antigravity CLI：訊息沒有進到 session**

`agy-bridge.log` 裡要先後出現 `connected to agy` 與 `agy conversation …`。沒有前者表示 agentcrew 連不上 agy（agy 改版後可能發生）；沒有後者表示終端機還沒開始過任何一輪，例如自己帶了 `-i` 而第一輪還沒跑完。

**opencode：`attach` 不認得 `--password`**

opencode 需要 1.19 以上，請升級 opencode。

**opencode：訊息送了但沒反應**

opencode 收到訊息時一律回成功，失敗（例如模型名稱不存在）只出現在它的事件裡。看 `opencode-bridge.log` 裡的 `session.error`，或 opencode 自己的紀錄。

**Grok：agent 說沒有 reply 工具**

Grok 的終端機開啟對話時會拔掉 agentcrew 的工具，agentcrew 會在幾秒內重新掛上。若一直沒有，看 `grok-bridge.log`；要回報問題時，以 `AGENTCREW_DEBUG_ACP=1 agcrew grok` 啟動，紀錄檔會多出 leader 的通知。

**本地模型回 `failed to parse grammar` 之類的錯誤**

通常是工具太多：實測某些 llama.cpp 端點在掛了數百個 MCP 工具時無法處理。先停用用不到的 MCP server。agentcrew 自己只有 8 個工具。

## 回報問題

到 [issues](https://github.com/BigGoChat/biggo-chat-agentcrew/issues) 開 issue，附上：

- `agcrew version` 與 CLI 的版本（`claude --version` 等）
- 作業系統
- 重現步驟
- 相關的紀錄檔片段（**先刪掉 token 與私人內容**）

安全問題請照 [SECURITY.md](../SECURITY.md) 私下回報。
