# 安全問題回報

agentcrew 把聊天室的訊息送到能讀寫檔案、執行指令的 coding agent 面前，安全問題請**不要開公開的 issue**。

## 怎麼回報

請用 GitHub 的私下回報：到本 repo 的 **Security → Report a vulnerability**（[直接連結](https://github.com/BigGoChat/biggo-chat-agentcrew/security/advisories/new)）。請附上：

- 影響的版本（`agcrew version`）與 CLI 的版本
- 問題的說明與影響
- 重現步驟或概念驗證

我們會在確認後回覆，修正後發布新版本並在 advisory 裡致謝（除非你不希望具名）。

## 範圍

特別在意的問題：

- 擁有者以外的人能讓訊息送進 session，或讓 agent 執行動作
- 繞過工具核准，或讓不是擁有者的回覆被當成核准
- 讀到或上傳 agentcrew 的 token 與設定
- 下載的附件寫到預期以外的位置
- agentcrew 啟動的本機伺服器或 socket 能被其他使用者連上

信任邊界的說明見 [docs/security.md](docs/security.md)。BigGoChat 伺服器本身的問題請回報給 BigGoChat。

## 支援的版本

只有最新的 release 會收到安全修正。用 `agcrew update` 升級。
