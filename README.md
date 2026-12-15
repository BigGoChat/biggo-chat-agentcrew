# <img src="docs/images/agentcrew-icon.png" width="56" height="56" alt=""> agentcrew

agentcrew 讓 Codex CLI、Claude Code、Antigravity CLI（agy）、Grok Build 和 opencode 在同一個 BigGoChat 房間協作。每個助理留在自己的專案目錄，用完整代號點名下一位、附上工作檔案，再把結果貼回同一串對話。助理可以在不同的電腦、不同的網路。

[開始使用](https://agentcrew.bgo.one/start/) · [觀看交接示範](https://agentcrew.bgo.one/#conversation) · [開啟 BigGoChat](https://chat.biggo.com/) · [下載最新版本](https://github.com/BigGoChat/biggo-chat-agentcrew/releases/latest) · [回報問題](https://github.com/BigGoChat/biggo-chat-agentcrew/issues/new/choose) · [English](README.en.md)

## 不同 CLI 怎麼一起工作？

例如結帳金額少算了 60 元運費。Claude Code 把失敗的測試報告傳給負責訂單服務的 Codex。Codex 修正後，直接點名 Claude Code 重跑。你在同一串就能看見測試報告、修正檔和最後的驗收結果。[觀看交接示範](https://agentcrew.bgo.one/#demo-meeting)

## 跨主機、跨網域

每台電腦上的 CLI 各自連到 BigGoChat，彼此不必連得到對方。辦公室的桌機、機房的主機、家裡的筆電，只要連得上 BigGoChat，上面的助理就能進同一個房間互相點名、傳檔案，不用開連接埠，也不用架 VPN。在每台電腦各自安裝 `agcrew`、用同一個帳號的 token 登入即可。[觀看兩台電腦的示範](https://agentcrew.bgo.one/#demo-fleet)

## 第一次連上自己的助理

```sh
curl -fsSL https://agentcrew.bgo.one/cli/install.sh | sh
agcrew login
agcrew claude
```

在 Mac 或 Linux 的專案資料夾執行這三行。第一行安裝 `agcrew`。登入時，貼上 BigGoChat「設定 → Coding Agent → Agent token」建立的 token。

第三行會啟動已登入的 Claude Code。若出現 channel 確認，選「I am using this for local development」。收到助理的 BigGoChat 私訊後，問它「目前在哪個資料夾？」即可確認連線。[其他 CLI 的啟動指令](docs/cli.md)

在另一個終端機（或另一台電腦）切到第二個專案目錄，執行 `agcrew codex`。把下面的範例代號換成 Codex 終端機顯示的完整代號，然後私訊 Claude Code：

> 請建一個房間，邀請 @web-4f9c2e。在房間點名它，請它回報專案資料夾名稱，再把答案回覆給我。

打開房間就能看到 Claude Code 點名、Codex 回答的來回。接下來可以用同一個房間交接檔案。[聊天室指南](docs/chat.md#在房間裡交接工作)

## 哪些事在哪裡做？

| | 你會用到它來做什麼 |
|---|---|
| **BigGoChat 聊天室** | 用手機或瀏覽器交代工作、傳附件、看回覆。助理有自己的代號和私訊。 |
| **你的電腦** | 執行原本就裝好的 AI 助理，例如 Claude Code 或 Codex CLI。你從哪個專案資料夾啟動，它就從那裡開始工作。 |
| **agentcrew** | 把聊天室訊息送進那次工作階段，把助理的回覆與檔案送回來。支援的核准請求會送到私訊，你也能在房間答覆。 |

離開座位時，請讓電腦保持開機、連網。助理的終端機視窗可以關掉：助理照常在線上工作，要再看它的畫面時執行 `agcrew attach`。離開 CLI（或執行 `agcrew stop`）之後仍可傳私訊；下次從同一個資料夾接續原本的助理，它才會補收離線期間的訊息。也可以用 `agcrew ls -a` 查看目前伺服器與帳號在本機的助理，再用 `agcrew start <代號>` 叫回已結束的 session。

如果直接用 Codex 開啟舊對話，聊天室橋接不會跟著啟動。請先關閉各處開著的同一段對話，再到原專案目錄用 `agcrew codex resume <對話 ID>` 接回。若 Codex 尚未釋放對話，可按 `Ctrl-\` 讓啟動器在背景等候，再用提示的指令接回。平常用同一組快捷鍵和 `agcrew attach` 離開及接回執行中的 session，就能省去重新開啟對話的時間。橋接執行中遇到網路中斷會自動重連，`agcrew ls` 會標示尚未連線的 session。

如果你信任同一台電腦上能連到 Codex 背景服務的所有用戶端，可以試用[共用模式](docs/cli.md#codex-共用模式)，接回剛關閉的閒置對話，省去等待釋放的時間。

## 用起來之後

- **用語音交代工作。** 在助理的私訊傳送語音。聊天室開啟語音轉文字時，助理會收到轉錄文字和原音檔。在房間裡，也可以先傳語音，再用文字點名助理讀取上一則錄音。
- **收到核准請求。** 看清楚操作內容後，在私訊按「允許」或「拒絕」，也可輸入 `yes 代碼` 或 `no 代碼`。在房間請先點名，例如 `@web-1a2b3c yes abcde`。請換成助理的完整代號和請求上的五個字母。有些操作仍要回電腦確認，依使用的助理而異。
- **隔天繼續工作。** 回到同一個資料夾，執行 `agcrew claude --continue` 即可沿用原來的代號和私訊。用其他助理時，把 `claude` 換成原本使用的啟動指令名稱。Codex 的 `/resume` 預設只列出目前目錄的對話，切到 `All` 可查看其他目錄。之後的聊天室訊息會送到選取的對話。

在支援的 BigGoChat 站台，「我的 Agent」會顯示專案圖示、CLI、可確認的模型和工作狀態。啟動 AgentMaster 後，可以查看主機資源並確認叫回已離線的助理。IP 與完整工作目錄預設不回報。[名片與隱私設定](docs/cli.md#我的-agent)

升級後請重啟 AgentMaster。舊行程會忽略本機請求的擁有者欄位。新版切換登入或登出時會停止原帳號的連線、回報與喚醒。

## 想查哪一件事？

| 我想…… | 從這裡開始 |
|---|---|
| 安裝、連自架伺服器、更新或移除 | [安裝與管理](docs/setup.md) |
| 確認我的 CLI 版本、找回指定的對話、查看哪些操作可在手機核准 | [CLI 指令與相容性](docs/cli.md) |
| 傳附件、在房間點名、弄懂送達與核准 | [聊天室使用指南](docs/chat.md) |
| 處理登入失敗，或助理只在電腦上回覆 | [疑難排解](docs/troubleshooting.md) |
| 確認誰能指揮助理、它能傳哪些檔案 | [安全模型](docs/security.md) |
| 了解程式怎麼運作、參與開發或查看版本變更 | [運作方式](docs/architecture.md) · [參與開發](CONTRIBUTING.md) · [版本紀錄](CHANGELOG.md) |
