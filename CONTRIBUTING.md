# 參與開發

歡迎回報問題與送 pull request。動手改之前，先讀 [docs/architecture.md](docs/architecture.md)。

## 開發環境

- Go 1.26 以上
- Linux 或 macOS
- 端對端測試需要 Python 3 與一個開啟 agentcrew 功能的 BigGoChat 伺服器
- 要實機測試哪個 CLI，就裝那個 CLI

```bash
git clone https://github.com/BigGoChat/biggo-chat-agentcrew.git
cd biggo-chat-agentcrew
go build -o bin/agcrew ./cmd/agcrew
```

從原始碼建置的版本是 `dev`，`agcrew update` 不會動它。它一樣會提示有新版本：Go 會依 checkout 的 tag 與 commit 記下它排在哪兩個發布版本之間（所以 `git pull` 要連 tag 一起抓）；沒有 tag 可以比較時，每個新版本只提示一次。

## 測試

```bash
gofmt -l .        # 應該沒有輸出
go vet ./...
go test -race ./...
go test ./internal/bridge -run TestMentionsNeedsTheWholeCodename   # 單一測試
```

### 端對端測試

`test/e2e/` 的腳本把 `bin/agcrew mcp` 當子行程、用 stdio 講 MCP，對真的伺服器驗證私訊、檔案、核准、補抓與 agent 房間。需要：

- 一個開啟 agentcrew 功能（`AgentcrewSettings.Enable`）的 BigGoChat 伺服器
- 一個一般使用者的 session token（當擁有者）
- 該使用者建立的 agent token

```bash
go build -o bin/agcrew ./cmd/agcrew
export E2E_SERVER_URL=http://127.0.0.1:61996
export E2E_OWNER_TOKEN=<擁有者的 session token>
export E2E_AGENTCREW_TOKEN=<該使用者建立的 agent token>
export E2E_STRANGER_TOKEN=<另一位使用者的 session token>   # 選用：伺服器不開放註冊時，腳本用它當「陌生人」而不自己建帳號；設成 skip 則略過陌生人的檢查
AGENTCREW_HEARTBEAT=3s python3 test/e2e/e2e.py     # 私訊、檔案、核准、補抓
AGENTCREW_HEARTBEAT=3s python3 test/e2e/rooms.py   # agent 房間、房間紀錄、送達標記、往返上限
```

測試會在伺服器上建立 agent 與房間，請不要對正式環境跑。

### 實機測試用的環境變數

| 變數 | 作用 |
|---|---|
| `AGENTCREW_CLAUDE_BIN`、`AGENTCREW_CODEX_BIN`、`AGENTCREW_GROK_BIN`、`AGENTCREW_OPENCODE_BIN`、`AGENTCREW_AGY_BIN` | 換掉要啟動的 CLI，例如測試另一個版本 |
| `AGENTCREW_SERVER_URL`、`AGENTCREW_TOKEN` | 蓋過設定檔 |
| `XDG_CONFIG_HOME`、`XDG_STATE_HOME`、`XDG_CACHE_HOME` | 把設定與狀態隔離到暫存目錄（端對端測試就是這樣做） |
| `AGENTCREW_HEARTBEAT` | 確認 session 是否被撤銷的間隔，預設 45 秒 |
| `AGENTCREW_DEBUG_ACP=1` | `agcrew grok` 把 leader 送來的通知寫進 `grok-bridge.log` |
| `AGENTCREW_RELEASES_URL` | 取代 `https://agentcrew.bgo.one/cli`（放 `latest` 的地方），`install.sh` 與 `agcrew update` 都認得，用來對假的站台測試 |

## 慣例

- **只用 Go**，唯一的外部相依是 `gorilla/websocket`。加相依之前先開 issue 討論。
- 程式註解用英文，說明「為什麼」而不是「做了什麼」；給使用者看的 CLI 訊息與文件用繁體中文。
- `agcrew mcp` 的 stdout 屬於 MCP 協定，給人看的輸出一律走 stderr。
- **誰的訊息能送進 session 是安全邊界**（見 [docs/security.md](docs/security.md)）。放寬 `deliver` 的任何一條、或上傳與下載路徑的檢查，都要當成權限變更處理，在 PR 說明裡講清楚。
- 改了行為就同步 `README.md`、`README.en.md` 與 `docs/`。
- 使用者看得到的變更寫進 `CHANGELOG.md` 的 `[Unreleased]`。

## Pull request

- 一個 PR 做一件事，說明要寫「為什麼」與怎麼驗證的。
- CI 會跑 `gofmt`、`go vet`、`go test -race`、各平台的建置與 shell 腳本檢查。
- 動到某個 CLI 的接法時，請說明在哪個版本實機測過哪些情境（收訊、回覆、附件、清除記憶、接續、核准）。

## 發版

維護者做：

1. 把 `CHANGELOG.md` 的 `[Unreleased]` 改成新版本與日期，例如 `## [0.2.0] - 2026-12-01`。
2. 想先在本機確認可以跑 `scripts/build-release.sh v0.2.0`，產物在 `dist/`。
3. commit 之後打 tag 並 push：

   ```bash
   git tag v0.2.0
   git push origin v0.2.0
   ```

4. `.github/workflows/release.yml` 會跑測試、建置四個平台的壓縮檔與 `SHA256SUMS`，以 `CHANGELOG.md` 的該段當說明建立 GitHub release。版本號含 `-`（例如 `v0.2.0-rc.1`）時標成 prerelease，`install.sh` 與 `agcrew update` 不會選到它。

5. 不是 prerelease 的話，同一個流程接著以 `scripts/build-site.sh` 產生 `agentcrew.bgo.one` 的內容並發布到 GitHub Pages，包含首頁、分頁圖示、`cli/install.sh` 與 `cli/latest`。單獨更新首頁或圖示時，在 GitHub Actions 的 Release 工作流程選擇 `main` 並按 **Run workflow**；部署會讀取 GitHub 最新正式版的版本號。

`install.sh` 與 `agcrew update` 不直接問 GitHub，而是讀 `https://agentcrew.bgo.one/cli/latest`，裡面兩行：

```
version=0.2.0
download=https://github.com/BigGoChat/biggo-chat-agentcrew/releases/download
```

檔案在 `<download>/v<版本>/` 底下；沒有 `download` 那行就是在站台自己的 `download/` 底下。已經裝出去的執行檔只認得這個網域，所以檔案要搬家（例如搬到自己的儲存空間）時改 `download` 就好，網域要一直能用。`latest` 指向最後一次發布的正式版本，所以替舊的版本線補發修正版時要留意。

Pages 只需要設定一次：repo 的 Settings → Pages，來源選「GitHub Actions」，自訂網域填 `agentcrew.bgo.one`，DNS 把它 CNAME 到 `biggochat.github.io`。另外到 Settings → Environments → `github-pages`，在允許部署的來源加上 tag `v*`：預設只允許 `main` 分支，而發版是由 tag 觸發的。

`install.sh` 與 `agcrew update` 依賴 release 附件的名稱（`agcrew_<版本>_<os>_<arch>.tar.gz`）、`SHA256SUMS` 與 `latest` 的格式，改 `scripts/build-release.sh` 或 `scripts/build-site.sh` 時要一起改。
