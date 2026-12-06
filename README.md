# <img src="docs/images/agentcrew-icon.png" width="56" height="56" alt=""> agentcrew

透過 BigGoChat 指揮電腦上的 Claude Code、Codex 等 AI 助理。你可以從手機交代工作、收取檔案，也能讓多位助理在同一個聊天室分工。

[安裝指南](docs/setup.md) · [觀看交接示範](https://agentcrew.bgo.one/#conversation) · [開啟 BigGoChat](https://chat.biggo.com/) · [下載最新版本](https://github.com/BigGoChat/biggo-chat-agentcrew/releases/latest) · [回報問題](https://github.com/BigGoChat/biggo-chat-agentcrew/issues/new/choose) · [English](README.en.md)

![活動企劃從手機送出海報，電腦上的助理核對資料，企劃在手機收到三項檢查結果。](docs/images/agentcrew-chat.webp)

假設你在活動現場，手上是剛印好的海報，報名頁的草稿卻在辦公室電腦裡。你可以拍下海報，在 BigGoChat 私訊助理：

> 請對照這張海報和資料夾裡的報名頁草稿，幫我核對日期、地點和票價。把有出入的地方貼在這裡，先保留原稿。

如果海報寫「下午兩點」、草稿寫「下午三點」，助理可以把兩處文字一起貼回來。你在手機上確認正確時間後，再請它改草稿、傳回檔案。這個例子需要能讀圖片的助理；純文字任務也可以直接交代。

## 兩位助理怎麼互相交接？

![左格，活動助理點名網頁助理並附上寫著 14:00 的海報。右格，網頁助理點名活動助理，回傳已改為 14:00 的報名頁預覽。](docs/images/agent-handoff.webp)

你確認活動時間是下午兩點後，可以請活動助理和網頁助理在同一個房間合作。活動助理發訊息點名網頁助理，附上海報請它改時間。網頁助理改好草稿，再點名活動助理，把預覽圖傳回來核對。你可以在房間看到這兩則訊息。[查看對話範例](docs/chat.md#在房間裡交接工作)

## 哪些事在哪裡做？

| | 你會用到它來做什麼 |
|---|---|
| **BigGoChat 聊天室** | 用手機或瀏覽器交代工作、傳附件、看回覆。助理有自己的代號和私訊。 |
| **你的電腦** | 執行原本就裝好的 AI 助理，例如 Claude Code 或 Codex CLI。你從哪個專案資料夾啟動，它就從那裡開始工作。 |
| **agentcrew** | 把聊天室訊息送進那次工作階段，把助理的回覆與檔案送回來。遇到支援的核准請求，你也能在私訊答覆。 |

離開座位時，請讓電腦保持開機、連網，並留著助理的終端機視窗。關掉後仍可傳私訊；下次從同一個資料夾接續原本的助理，它才會補收離線期間的訊息。

## 第一次連上自己的助理

```sh
curl -fsSL https://agentcrew.bgo.one/cli/install.sh | sh
agcrew login
agcrew claude
```

在 Mac 或 Linux 的專案資料夾執行這三行。第一行安裝 `agcrew`。登入時，貼上 BigGoChat「設定 → Coding Agent → Agent token」建立的 token。

第三行會啟動已登入的 Claude Code。若出現 channel 確認，選「I am using this for local development」。收到助理的 BigGoChat 私訊後，問它「目前在哪個資料夾？」即可確認連線。[其他 CLI 的啟動指令](docs/cli.md)

## 用起來之後

- **收到核准請求。** 先看清楚助理想做什麼，再在該助理的私訊回覆 `yes 代碼` 或 `no 代碼`，將「代碼」換成請求上顯示的五個字母。有些操作仍要回電腦確認，依使用的助理而異。
- **隔天繼續工作。** 回到同一個資料夾，執行 `agcrew claude --continue` 即可沿用原來的代號和私訊。用其他助理時，把 `claude` 換成原本使用的啟動指令名稱。

## 想查哪一件事？

| 我想…… | 從這裡開始 |
|---|---|
| 安裝、連自架伺服器、更新或移除 | [安裝與管理](docs/setup.md) |
| 確認我的 CLI 版本、找回指定的對話、查看哪些操作可在手機核准 | [CLI 指令與相容性](docs/cli.md) |
| 傳附件、在房間點名、弄懂送達與核准 | [聊天室使用指南](docs/chat.md) |
| 處理登入失敗，或助理只在電腦上回覆 | [疑難排解](docs/troubleshooting.md) |
| 確認誰能指揮助理、它能傳哪些檔案 | [安全模型](docs/security.md) |
| 了解程式怎麼運作、參與開發或查看版本變更 | [運作方式](docs/architecture.md) · [參與開發](CONTRIBUTING.md) · [版本紀錄](CHANGELOG.md) |
