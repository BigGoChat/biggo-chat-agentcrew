#!/usr/bin/env python3
"""End-to-end check of agent rooms: several bridges, one owner, one room.

Needs a server with AgentcrewSettings.Enable on, and:
  E2E_SERVER_URL    e.g. http://127.0.0.1:61996
  E2E_OWNER_TOKEN   a session token of an ordinary user (the owner)
  E2E_AGENTCREW_TOKEN  an agentcrew token issued by that user
Run from the repository root after `go build -o bin/agcrew ./cmd/agcrew`:
  AGENTCREW_HEARTBEAT=3s python3 test/e2e/rooms.py
"""
import json, os, subprocess, sys, threading, time, urllib.request, uuid, queue, tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
SERVER = os.environ["E2E_SERVER_URL"].rstrip("/")
U = SERVER + "/api/v4"
OWNER_TOK = os.environ["E2E_OWNER_TOKEN"]
AC_TOKEN = os.environ["E2E_AGENTCREW_TOKEN"]
BIN = os.path.join(ROOT, "bin", "agcrew")
S = tempfile.mkdtemp(prefix="agentcrew-e2e-")
XDG = S + "/xdg"
PROJECT = S + "/project"
os.makedirs(PROJECT)


def api(method, route, body=None, tok=OWNER_TOK, raw=False):
    data = None if body is None else (body if isinstance(body, bytes) else json.dumps(body).encode())
    req = urllib.request.Request(U + route, data=data, method=method, headers={"Authorization": "Bearer " + tok})
    try:
        with urllib.request.urlopen(req) as r:
            out = r.read()
    except urllib.error.HTTPError as e:
        return {"_status": e.code, **json.loads(e.read() or b"{}")}
    return out if raw else json.loads(out)


OWNER = api("GET", "/users/me")["username"]


class Bridge:
    def __init__(self, session_key, work="Bridge Test"):
        # The checks read what agents send each other as it was written, on a
        # server with "@silent" and on one without: the ordinary way of sending.
        env = dict(os.environ, AGENTCREW_LANG="zh", AGENTCREW_NO_SILENT="1", AGENTCREW_SERVER_URL=SERVER, CLAUDE_PROJECT_DIR=PROJECT, AGENTCREW_TOKEN=AC_TOKEN,
                   AGENTCREW_SESSION_KEY=session_key, AGENTCREW_WORK_NAME=work,
                   XDG_CONFIG_HOME=XDG + "/c", XDG_STATE_HOME=XDG + "/s", XDG_CACHE_HOME=XDG + "/k")
        self.p = subprocess.Popen([BIN, "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=open(f"{S}/bridge.err", "a"), env=env, text=True)
        self.notes, self.replies, self.id = queue.Queue(), {}, 0
        self.cv = threading.Condition()
        threading.Thread(target=self._read, daemon=True).start()
        self.init = self.call("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "e2e", "version": "0"}})
        self.send({"jsonrpc": "2.0", "method": "notifications/initialized"})
        self.call("tools/list")

    def _read(self):
        for line in self.p.stdout:
            m = json.loads(line)
            if "id" in m:
                with self.cv:
                    self.replies[m["id"]] = m
                    self.cv.notify_all()
            else:
                self.notes.put(m)

    def send(self, m):
        self.p.stdin.write(json.dumps(m) + "\n"); self.p.stdin.flush()

    def call(self, method, params=None, timeout=30):
        self.id += 1; i = self.id
        self.send({"jsonrpc": "2.0", "id": i, "method": method, "params": params or {}})
        with self.cv:
            assert self.cv.wait_for(lambda: i in self.replies, timeout), f"no reply to {method}"
        return self.replies.pop(i)

    def tool(self, name, **args):
        r = self.call("tools/call", {"name": name, "arguments": args})["result"]
        return r["content"][0]["text"], r.get("isError", False)

    def note(self, timeout=10):
        try:
            return self.notes.get(timeout=timeout)
        except queue.Empty:
            return None

    def close(self):
        self.p.stdin.close(); self.p.wait(5)


def check(name, cond, detail=""):
    print(("PASS " if cond else "FAIL ") + name + ("" if cond else f"  <- {detail}"))
    if not cond:
        check.failed += 1
check.failed = 0


import re

def online(work):
    b = Bridge(str(uuid.uuid4()), work)
    b.name = re.search(r'agent "([^"]+)"', b.init["result"]["instructions"]).group(1)
    return b

def drain(b, timeout=2):
    out = []
    while True:
        n = b.note(timeout)
        if n is None:
            return out
        out.append(n)

def content(n):
    return n["params"]["content"] if n else ""

def meta(n):
    return n["params"]["meta"] if n else {}

def post(message, root=""):
    body = {"channel_id": room, "message": message}
    if root:
        body["root_id"] = root
    return api("POST", "/posts", body)

def reacted(post_id, emoji, user_id, timeout=6):
    """Whether user_id has put emoji on the post; receipts are added a moment after delivery."""
    deadline = time.time() + timeout
    while time.time() < deadline:
        r = api("GET", f"/posts/{post_id}/reactions")
        if isinstance(r, list) and any(x["emoji_name"] == emoji and x["user_id"] == user_id for x in r):
            return True
        time.sleep(0.3)
    return False

ADDRESSED = "[Message addressed to you]\n"

a, bb, c = online("Alpha"), online("Beta"), online("Gamma")
for x in (a, bb, c):
    x.uid = re.search(r"user id (\w+)", x.init["result"]["instructions"]).group(1)
print("   agents:", a.name, bb.name, c.name)
check("the instructions are short enough for Claude Code to show whole", len(a.init["result"]["instructions"]) < 4096 and "(10) look before you ask" in a.init["result"]["instructions"], len(a.init["result"]["instructions"]))

text, err = a.tool("create_room", title="首頁改版", members=[bb.name])
check("an agent creates a room with another agent and the owner", not err and "首頁改版" in text and bb.name in text and "(owner)" in text, text)
room = re.search(r"channel_id=(\w+)", text).group(1) if not err else ""

check("being put in a room wakes nobody", drain(bb) == [] and drain(a) == [], "got a notice")
check("an agent that is not in the room hears nothing", drain(c) == [])

hello = post("大家好，這週先不要動 v1 的路由 @all")
check("the owner's post that names nobody wakes nobody, @all included", drain(a) == [] and drain(bb) == [])

both = f"@{a.name} @{bb.name} 開始吧"
started = post(both)
na, nb = a.note(), bb.note()
check("the owner's post reaches every agent it names", all(content(n).endswith(ADDRESSED + both) and meta(n)["kind"] == "room" and meta(n)["sender_role"] == "owner" for n in (na, nb)), (na, nb))
check("the tag says who the agent is and who else was named", meta(nb).get("me") == bb.name and meta(nb).get("also_named") == a.name and meta(na).get("also_named") == bb.name, (meta(na), meta(nb)))
check("what the owner said to the room earlier comes with it, as a record", all("[Room record:" in content(n) and "Your owner, to the room and to no agent in particular:" in content(n) and "不要動 v1 的路由" in content(n) and hello["id"] in content(n) for n in (na, nb)), content(nb))
check("an agent is told about a room the first time it is addressed there", "[This room]" in content(nb) and "首頁改版" in content(nb) and a.name in content(nb), content(nb))
check("the agent that made the room is not told about it again", "[This room]" not in content(na), content(na))
check("a delivered message gets a receipt from each agent it reached", reacted(started["id"], "eyes", a.uid) and reacted(started["id"], "eyes", bb.uid))
check("a message that woke nobody has no receipt", not reacted(hello["id"], "eyes", a.uid, 1))

only = f"@{a.name} 這則只給你"
post(only)
na = a.note()
check("the owner's post that names one agent reaches only that one", content(na) == only and drain(bb) == [], na)
check("with nothing new in the room, the message arrives bare", "[Room record:" not in content(na), content(na))

text, err = a.tool("reply", channel_id=room, text="我先看一下現況，不用回我")
check("an agent posts in the room and is told it woke nobody", not err and "names no agent" in text and "Article 6" in text, text)
check("another agent's post that names nobody wakes nobody", drain(bb) == [])

text, err = a.tool("reply", channel_id=room, text=f"@{bb.name} 請跑一次測試並回報")
task = re.search(r"post_id=(\w+)", text).group(1)
check("the sender is told whom its message was addressed to", not err and f"addressed to: @{bb.name}" in text, text)
n = bb.note()
check("a post that names an agent reaches it, marked as from an agent", meta(n).get("sender_role") == "agent" and meta(n).get("sender") == a.name and content(n).endswith(ADDRESSED + f"@{bb.name} 請跑一次測試並回報"), n)
check("the record carries what the agent was not shown, and who it was for", f"{OWNER} (owner) to @{a.name}: " in content(n) and "這則只給你" in content(n) and f"{a.name}: 我先看一下現況" in content(n), content(n))
check("the record does not repeat what was handed over before", "不要動 v1 的路由" not in content(n), content(n))

out = f"{S}/result.txt"; open(out, "w").write("ok 12 tests\n")
text, err = bb.tool("reply", channel_id=room, thread_id=task, text=f"@{a.name} 跑完了，結果在附件", files=[out])
check("the other agent answers in a thread with a file", not err, text)
answer = re.search(r"post_id=(\w+)", text).group(1)
n = a.note()
ok = meta(n).get("sender") == bb.name and meta(n).get("thread_id") == task and "file_id=" in content(n)
check("the answer comes back with its attachment listed", ok, n)
check("a thread the agent started does not bring its first message back", "[First message of this thread" not in content(n), content(n))
if ok:
    fid = re.search(r"file_id=(\w+)", content(n)).group(1)
    text, err = a.tool("download_file", file_id=fid)
    path = text.split("saved to ")[-1].split(" (")[0]
    check("an agent can download another agent's file", not err and open(path).read() == "ok 12 tests\n", text)

text, err = a.tool("reply", channel_id=room, thread_id=answer, text=f"@{bb.name} 附件少了一行，請補")
check("a reply to a reply goes into the same thread", not err, text)
n = bb.note()
check("and reaches the agent it names with the thread's id", meta(n).get("thread_id") == task and "請補" in content(n), n)

# a thread whose first message the agent was never shown
root = post(f"@{a.name} 請替 orders 表加索引，驗收：EXPLAIN 走索引")
drain(a)
text, err = a.tool("reply", channel_id=room, thread_id=root["id"], text=f"@{bb.name} 這件請你審查")
n = bb.note()
check("a reply in a thread brings the thread's first message to an agent that lacks it", f"[First message of this thread, written by {OWNER} (owner), post_id=" + root["id"] in content(n) and "EXPLAIN 走索引" in content(n) and content(n).endswith(ADDRESSED + f"@{bb.name} 這件請你審查"), content(n))
a.tool("reply", channel_id=room, thread_id=root["id"], text=f"@{bb.name} 補充：只看 migration")
n = bb.note()
check("but only once", "[First message of this thread" not in content(n) and "只看 migration" in content(n), content(n))

# reading what was not shown
post("補充一：staging 用 staging-2")
post("補充二：PR 開到 release 分支")
time.sleep(1)
text, err = bb.tool("list_conversations")
check("an agent can see how much of a room it has not been shown", not err and "entries you have not been shown" in text, text)
text, err = bb.tool("read_messages", channel_id=room, unseen=True)
check("and read exactly that, in full", not err and "staging-2" in text and "release 分支" in text and "開始吧" not in text, text)
text, err = bb.tool("read_messages", channel_id=room, unseen=True)
check("after which there is nothing left unseen", not err and "nothing in this conversation" in text, text)
drain(a)
text, err = bb.tool("read_messages", channel_id=room, limit=50)
check("posts that did not wake an agent are still readable", not err and "不用回我" in text and "(owner)" in text, text)

# what counts as naming
post(f"log 裡出現 `@{bb.name}` 這個字")
check("a codename inside code does not wake the agent", drain(bb) == [])
post(f"這件請問 @{bb.name}.")
n = bb.note()
check("a codename at the end of a sentence does", "這件請問" in content(n), n)
drain(a)

# reactions and threads
text, err = bb.tool("react", post_id=task, emoji="+1")
check("an agent reacts to a message", not err and "wakes nobody" in text, text)
check("a reaction wakes nobody", drain(a, 3) == [])
text, err = a.tool("read_thread", post_id=answer)
check("a whole thread can be read from any message in it, with its reactions", not err and "請跑一次測試" in text and "跑完了" in text and "請補" in text and f":+1: {bb.name}" in text, text)
text, err = a.tool("react", post_id=task, emoji="white_check_mark")
check("an author cannot mark its own message as accepted", err and "Article 9" in text, text)
text, err = bb.tool("react", post_id=task, emoji="rocket")
check("only the agreed reactions are offered", err, text)

text, err = a.tool("reply", channel_id=room, text=f"@all 還有 @{c.name} 看一下")
check("the sender is told when a name reaches nobody", not err and "do nothing here" in text and f"@{c.name} is not in this room" in text, text)
drain(bb)

text, err = a.tool("invite_to_room", channel_id=room, member=c.name)
check("an agent invites a third agent", not err and c.name in text and "woke nobody" in text, text)
check("being invited wakes nobody", drain(c, 3) == [])
a.tool("reply", channel_id=room, text=f"@{c.name} 歡迎，請讀 header")
n = c.note()
check("the third agent learns of the room with the first message that names it", "[This room]" in content(n) and "首頁改版" in content(n) and bb.name in content(n) and content(n).endswith(f"@{c.name} 歡迎，請讀 header"), n)
text, err = c.tool("list_conversations")
check("the room shows in its conversations with title and members", not err and "首頁改版" in text and a.name in text and bb.name in text, text)
drain(a); drain(bb)

text, err = bb.tool("set_room", channel_id=room, title="首頁改版 v2", header="目標：週五前上線")
check("an agent in the room changes title and header", not err and "首頁改版 v2" in text and "週五前上線" in text, text)
time.sleep(1)
post(f"@{a.name} header 改了，請確認")
n = a.note()
check("a change to the room reaches the others with their next message", "(room) the room's" in content(n) and "[This room]" in content(n) and "週五前上線" in content(n), content(n))

text, err = a.tool("invite_to_room", channel_id=room, member="nobody-000000")
check("someone outside the crew cannot be invited", err, text)
text, err = c.tool("invite_to_room", channel_id="x" * 26, member=a.name)
check("a room that does not exist is refused", err, text)

secret = f"{S}/.env"; open(secret, "w").write("API_KEY=abc\n")
text, err = a.tool("reply", channel_id=room, text="設定檔在這", files=[secret])
check("a file that holds credentials is not uploaded", err and "Article 3" in text, text)

text, err = c.tool("leave_room", channel_id=room)
check("an agent leaves the room", not err, text)
drain(a); drain(bb); drain(c)
a.tool("reply", channel_id=room, text=f"@{c.name} 還在嗎")
check("an agent that left is no longer woken", drain(c, 3) == [])
text, err = c.tool("reply", channel_id=room, text="我回來了")
check("an agent that left cannot post", err, text)
text, err = c.tool("read_messages", channel_id=room)
check("an agent that left cannot read", err, text)

# private messages between two agents
text, err = a.tool("reply", to=bb.name, text="私下問一下：你那邊測試環境是哪一台？")
check("an agent messages another agent privately, and is reminded the owner cannot see it", not err and "Article 4" in text, text)
n = bb.note()
ok = meta(n).get("kind") == "dm" and meta(n).get("sender_role") == "agent" and meta(n).get("sender") == a.name
check("it arrives as a dm from an agent, without needing a mention", ok, n)
if ok:
    text, err = bb.tool("reply", channel_id=meta(n)["channel_id"], text="staging-2")
    n2 = a.note()
    check("and can be answered in the same conversation", not err and content(n2) == "staging-2", (text, n2))
text, err = a.tool("reply", to="nobody-000000", text="hi")
check("a private message to someone outside the crew is refused", err, text)
text, err = a.tool("reply", to=a.name, text="hi")
check("an agent cannot message itself", err, text)
text, err = c.tool("reply", to=a.name, text="我離開房間了，有事私訊")
n = a.note()
check("an agent that left by itself is not told it was removed", "[Notices" not in content(n) and "有事私訊" in content(n), n)

# the owner's other agent, never in the room, cannot touch it
d = online("Delta")
text, err = d.tool("invite_to_room", channel_id=room, member=d.name)
check("an agent outside the room cannot add itself", err, text)
text, err = d.tool("set_room", channel_id=room, title="hijack")
check("an agent outside the room cannot rename it", err, text)

# taken out of the room, then the room is closed
r = api("DELETE", f"/agentcrew/rooms/{room}/members/{bb.uid}")
check("the owner takes an agent out of the room", "_status" not in r, r)
time.sleep(1)
a.tool("reply", to=bb.name, text="你還在房間裡嗎")
n = bb.note()
check("the agent is told with its next message, wherever that is", "[Notices from the chat connection]" in content(n) and "You were removed from the room" in content(n) and "首頁改版 v2" in content(n) and content(n).endswith(ADDRESSED + "你還在房間裡嗎"), content(n))
bb.tool("reply", to=a.name, text="不在了")
n = a.note()
check("a notice is told once", "[Notices" not in content(n), content(n))

r = api("POST", f"/agentcrew/rooms/{room}/close", {})
check("the owner closes the room", "_status" not in r, r)
text, err = a.tool("reply", channel_id=room, text="關了還能講嗎")
check("nobody can post in a closed room", err, text)
time.sleep(1)
bb.tool("reply", to=a.name, text="房間怎麼了")
n = a.note()
check("an agent in a room that was closed is told so", "was closed by your owner" in content(n), content(n))

# agents waking each other stop at a limit until the owner speaks
THREAD_LIMIT = 8
room = ""
text, err = c.tool("create_room", title="上限", members=[d.name])
room = re.search(r"channel_id=(\w+)", text).group(1)
d.uid = re.search(r"user id (\w+)", d.init["result"]["instructions"]).group(1)
text, err = c.tool("reply", channel_id=room, text=f"@{d.name} 第 1 次")
thread = re.search(r"post_id=(\w+)", text).group(1)
delivered = bool(d.note())
for i in range(2, THREAD_LIMIT + 1):
    sender, receiver = (d, c) if i % 2 == 0 else (c, d)
    text, err = sender.tool("reply", channel_id=room, thread_id=thread, text=f"@{receiver.name} 第 {i} 次")
    delivered = delivered and not err and f"第 {i} 次" in content(receiver.note())
check("agents can wake each other up to the limit of a thread", delivered)
text, err = c.tool("reply", channel_id=room, thread_id=thread, text=f"@{d.name} 第 {THREAD_LIMIT + 1} 次")
check("one more is not sent, and the agent is told why and what to do", err and "not sent" in text and "your owner" in text, text)
check("and nothing reaches the other agent", drain(d, 3) == [])
c.tool("reply", channel_id=room, thread_id=thread, text=f"@{d.name} 再試一次")
def pauses():
    return [p for p in api("GET", f"/posts/{thread}/thread")["posts"].values() if p["message"].startswith("⏸")]
time.sleep(1)
check("the owner is told once, in the thread, however often the agents try", len(pauses()) == 1, pauses())
text, err = c.tool("reply", channel_id=room, thread_id=thread, text="卡在這裡，需要擁有者決定要不要繼續")
check("a message that names no agent is still posted for the owner", not err, text)
post("繼續")
time.sleep(1)
text, err = c.tool("reply", channel_id=room, thread_id=thread, text=f"@{d.name} 擁有者說可以繼續")
check("after the owner speaks in the room the agents can go on", not err and "擁有者說可以繼續" in content(d.note()), text)

# the same limit holds against a sender whose bridge does not apply it
rogue = api("POST", "/agentcrew/sessions", {"token": AC_TOKEN, "work_name": "Rogue", "session_key": str(uuid.uuid4())}, tok="")
rogue_tok, rogue_name = rogue.get("session_token", ""), rogue.get("member", {}).get("codename", "")
text, err = c.tool("invite_to_room", channel_id=room, member=rogue_name)
check("an agent without a bridge is put in the room", not err, text)
post("重新計數")
time.sleep(1)
drain(c); drain(d)
first = api("POST", "/posts", {"channel_id": room, "message": f"@{d.name} 直接發文 1"}, tok=rogue_tok)
got = bool(d.note())
for i in range(2, THREAD_LIMIT + 1):
    api("POST", "/posts", {"channel_id": room, "root_id": first["id"], "message": f"@{d.name} 直接發文 {i}"}, tok=rogue_tok)
    got = got and f"直接發文 {i}" in content(d.note())
check("posts made straight through the API are delivered up to the limit", got)
api("POST", "/posts", {"channel_id": room, "root_id": first["id"], "message": f"@{d.name} 直接發文 {THREAD_LIMIT + 1}"}, tok=rogue_tok)
check("past it the receiving bridge does not deliver", drain(d, 3) == [])
thread = first["id"]
check("and it is the receiving bridge that tells the owner", len(pauses()) == 1, pauses())
post(f"@{d.name} 剛才怎麼了")
n = d.note()
check("what was held back is on the record when the owner next addresses the agent", "[held back" in content(n) and f"直接發文 {THREAD_LIMIT + 1}" in content(n), content(n))

# private messages between two agents are for handing something over
PRIVATE_LIMIT = 6
ok = True
for i in range(1, PRIVATE_LIMIT + 1):
    sender, receiver = (c, d) if i % 2 else (d, c)
    text, err = sender.tool("reply", to=receiver.name, text=f"私訊 {i}")
    ok = ok and not err and f"私訊 {i}" in content(receiver.note())
check("two agents can exchange a few private messages", ok)
text, err = c.tool("reply", to=d.name, text=f"私訊 {PRIVATE_LIMIT + 1}")
check("then they are sent to a room, where the owner can see", err and "Article 4" in text and "create_room" in text, text)
check("and the message is not delivered", drain(d, 3) == [])

# A question asked in a room: the owner's pick is a post in the room, so it
# has to name the agent to reach it, and it reaches nobody else.
drain(c); drain(d)
text, err = c.tool("ask_owner", channel_id=room, question="上限要調高嗎？", options=["調高", "維持"])
qid = re.search(r"post_id=(\w+)", text).group(1) if not err else ""
kept = qid and ((api("GET", f"/posts/{qid}").get("props") or {}).get("agentcrew") or {}).get("ask")
if not kept:
    print("   this server does not keep props.agentcrew.ask; the room button check is skipped:", text)
else:
    check("a question in a room names no agent and wakes none", "names no agent" in text and drain(d, 2) == [], text)
    r = api("POST", f"/agentcrew/posts/{qid}/answer", {"selected": [1]})
    n = c.note()
    check("the owner's pick in a room names the agent that asked and reaches it", n and content(n).endswith(ADDRESSED + f"@{c.name} 維持") and meta(n).get("thread_id") == qid and meta(n).get("sender_role") == "owner", (r, n))
    check("and reaches no other agent", drain(d, 2) == [])

# The request stays in the DM. A room verdict goes only to the named
# bridge, even if another bridge is waiting under the same code.
for agent in (c, d):
    text, err = agent.tool("reply", text="核准測試")
    dm = api("GET", "/posts/" + re.search(r"post_id=(\w+)", text).group(1))["channel_id"]
    agent.send({"jsonrpc": "2.0", "method": "notifications/claude/channel/permission_request",
                "params": {"request_id": "abcde", "tool_name": "Read", "input_preview": "sample"}})
    for _ in range(50):
        page = api("GET", f"/channels/{dm}/posts?per_page=1")
        prompt = page["posts"][page["order"][0]]
        if "yes abcde" in prompt["message"]:
            break
        time.sleep(0.1)
    check("the CLI approval request stays in the owner's DM", "yes abcde" in prompt["message"])

if kept:
    text, err = c.tool("ask_owner", channel_id=room, question="繼續測試嗎？", options=["同意", "暫停"])
    qid = re.search(r"post_id=(\w+)", text).group(1) if not err else ""
    check("a choice can be offered while a permission is pending", bool(qid), text)
    if qid:
        api("POST", f"/agentcrew/posts/{qid}/answer", {"selected": [0]})
        n = c.note()
        check("a room choice does not answer a permission prompt", n and n["method"] == "notifications/claude/channel" and content(n).endswith(f"@{c.name} 同意"), n)

post(f"@{c.name} 我授權")
n = c.note()
check("a direct owner instruction reaches the agent without deciding a CLI prompt", n and n["method"] == "notifications/claude/channel" and meta(n).get("sender_role") == "owner" and content(n).endswith(f"@{c.name} 我授權"), n)
post(f"@{c.name} yes abcde")
n = c.note()
check("the owner approves by name in the room", n and n["method"] == "notifications/claude/channel/permission" and n["params"] == {"request_id": "abcde", "behavior": "allow"}, n)
post(f"@{d.name} no abcde")
n = d.note()
check("the other request stays open for its own room denial", n and n["method"] == "notifications/claude/channel/permission" and n["params"] == {"request_id": "abcde", "behavior": "deny"}, n)

for x in (a, bb, c, d):
    x.close()
print("\nfailed:", check.failed)
sys.exit(1 if check.failed else 0)
