"use strict";

const ORDER = ["wait", "done", "work", "idle", "unk"];
const LABEL = {wait: "返事待ち", done: "完了", work: "作業中", idle: "待機", unk: "不明"};
const LATE_MS = 30 * 60 * 1000;
const REFRESH_MS = 3000;

const esc = s => String(s).replace(/[&<>"]/g, c => ({"&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;"}[c]));
const pad = n => String(n).padStart(2, "0");
const hm = d => `${pad(d.getHours())}:${pad(d.getMinutes())}`;
const hms = d => `${hm(d)}:${pad(d.getSeconds())}`;

const store = {
  get(k, d) { try { const v = localStorage.getItem(k); return v === null ? d : JSON.parse(v); } catch (_) { return d; } },
  set(k, v) { try { localStorage.setItem(k, JSON.stringify(v)); } catch (_) {} },
};
// 以前の「返事待ち」は完了も含んでいたため、完了がない保存値には返事待ちと同じ選択を引き継ぐ。
const savedFilter = store.get("hitsujiban-filter", ORDER);
if (!savedFilter.includes("done") && savedFilter.includes("wait")) savedFilter.push("done");
let active = new Set(savedFilter.filter(st => ORDER.includes(st)));
let view = store.get("hitsujiban-view", "card");
let sort = store.get("hitsujiban-sort", "herdr"); // herdr: herdr の順 / urgent: 急ぐ順
let notify = store.get("hitsujiban-notify", false); // 返事待ちと完了を通知するか
const ATTENTION = new Set(["wait", "done"]); // 人が見るべき状態。通知と favicon の件数の対象
let prevStatus = null; // ペイン ID → 前回の状態。開いた直後（null）は通知しない

let data = [];          // [{ws, s:[…]}]
let updatedAt = null;   // Date
let status = "loading"; // loading | ok | error | stale（サーバーは応答したが herdr から読めない）
let herdrError = "";    // stale のときの理由
let notice = "";        // 一時的な知らせ
// 終了したペイン ID。herdr の次の読み取りで消えるまで、画面から先に外しておく
const ended = new Set();

function elapsed(iso) {
  if (!iso) return {el: "", ms: 0};
  const ms = Math.max(0, Date.now() - new Date(iso).getTime());
  const min = Math.floor(ms / 60000);
  if (min < 60) return {el: `${min}分`, ms};
  if (min < 24 * 60) return {el: `${Math.floor(min / 60)}時間`, ms};
  return {el: `${Math.floor(min / 1440)}日`, ms};
}

function promptTime(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  const now = new Date();
  const today = d.getFullYear() === now.getFullYear() && d.getMonth() === now.getMonth() && d.getDate() === now.getDate();
  return today ? hm(d) : `${d.getMonth() + 1}/${d.getDate()} ${hm(d)}`;
}

function toView(body) {
  // 一覧から消えたペインは、もう外しておく必要がない
  const alive = new Set(body.workspaces.flatMap(w => w.sessions.map(x => x.pane_id)));
  ended.forEach(id => { if (!alive.has(id)) ended.delete(id); });
  return body.workspaces.map(w => ({
    ws: w.name,
    s: w.sessions.filter(x => !ended.has(x.pane_id)).map(x => {
      const {el, ms} = elapsed(x.last_activity);
      return {
        id: x.pane_id, st: x.status, el, ms, late: (x.status === "wait" || x.status === "done") && ms > LATE_MS,
        ss: x.summary_state, sum: x.title || null, now: x.now || null, t: promptTime(x.prompt_at), p: x.prompt, pr: x.pr,
      };
    }),
  }));
}

// 30 分を超えた返事待ちと完了は、バッジを塗りつぶして遅れを示す。
const icon = st => `<svg class="ico" aria-hidden="true"><use href="#st-${st}"/></svg>`;
const fence = `<svg class="ico ws-ico" aria-hidden="true"><use href="#ws-fence"/></svg>`; // workspace（牧草地）の印
const badge = x => `<span class="badge b-${x.st}${x.late ? " is-late" : ""}">${icon(x.st)}${LABEL[x.st]}${x.el ? " " + x.el : ""}</span>`;
const PENDING = {
  empty: ["まだ発言がありません", "発言と応答があると要約します。"],
  failed: ["要約を作れませんでした", "1 分ほどしてから作り直します。"],
  pending: ["要約を作成中…", "状況をまとめています…"],
};
const pendingText = x => PENDING[x.ss] || PENDING.pending;
const sumHtml = x => x.sum ? esc(x.sum) : `<span class="pending">${pendingText(x)[0]}</span>`;
const nowHtml = x => x.now ? esc(x.now) : `<span class="pending">${pendingText(x)[1]}</span>`;
const prHtml = x => x.pr ? `<a class="pr" href="${esc(x.pr.url)}" target="_blank" rel="noopener">${esc(x.pr.label)}</a>` : "";
const endHtml = x => `<button type="button" class="end" data-end="${esc(x.id)}" aria-label="セッションを終了" title="セッションを終了"><svg width="16" height="16" aria-hidden="true"><use href="#i-x"/></svg></button>`;
const timeHtml = x => x.t ? `<time>${esc(x.t)}</time>` : "";

function counts() {
  const c = {wait: 0, done: 0, work: 0, idle: 0, unk: 0};
  data.forEach(g => g.s.forEach(x => c[x.st]++));
  return c;
}

function headerText(shown, total) {
  if (notice) return notice;
  if (status === "error") return updatedAt ? `更新に失敗しました（${hms(updatedAt)} の情報）` : "更新に失敗しました";
  if (status === "stale") return updatedAt ? `herdr から読めません（${hms(updatedAt)} の情報）` : "herdr から読めません";
  if (!updatedAt) return "herdr から情報を取得しています…";
  return `${shown} / ${total} セッション ・ ${hms(updatedAt)} 更新`;
}

// patch は中身が変わったときだけ el を描き直す。3 秒ごとの更新で、選択中のテキストやフォーカスを消さないため。
// 描き直したときは、フォーカスしていたカード・行・ボタンに同じ data-go か data-st の要素へフォーカスを戻す。
const rendered = new WeakMap(); // 要素 → 最後に入れた HTML
function patch(el, html) {
  if (rendered.get(el) === html) return;
  const a = document.activeElement;
  let key = null;
  if (a && el.contains(a)) {
    if (a.dataset.go !== undefined) key = `[data-go="${CSS.escape(a.dataset.go)}"]`;
    else if (a.dataset.st !== undefined) key = `[data-st="${CSS.escape(a.dataset.st)}"]`;
    else if (a.dataset.end !== undefined) key = `[data-end="${CSS.escape(a.dataset.end)}"]`;
  }
  el.innerHTML = html;
  rendered.set(el, html);
  if (key) el.querySelector(key)?.focus({preventScroll: true});
}

// urgentCmp は急ぐ順の比較。状態の順（返事待ち→完了→作業中→待機→不明）に並べる。
// 同じ状態のとき、返事待ちと完了は人の対応を待っているので最後の動きから長くたった順に、
// それ以外は待たせている相手がいないので最近動いた順に並べる。最後に動いた時刻がわからないものは末尾に置く。
const AWAITING = new Set(["wait", "done"]);
const urgentCmp = (a, b) =>
  ORDER.indexOf(a.st) - ORDER.indexOf(b.st) ||
  !a.el - !b.el ||
  (AWAITING.has(a.st) ? b.ms - a.ms : a.ms - b.ms);

// arrange は絞り込んだ一覧を並び順に合わせて並べる。急ぐ順では、列も先頭のセッションが急ぐ順に並べる。
function arrange(groups) {
  if (sort !== "urgent") return groups;
  return groups
    .map(g => ({ws: g.ws, s: [...g.s].sort(urgentCmp)}))
    .sort((a, b) => urgentCmp(a.s[0], b.s[0]));
}

const canNotify = () => "Notification" in window && Notification.permission === "granted";

// notifyChanges は、前回から返事待ちか完了に変わったセッションを通知する。
function notifyChanges() {
  const next = new Map();
  const changed = [];
  data.forEach(g => g.s.forEach(x => {
    next.set(x.id, x.st);
    if (prevStatus && ATTENTION.has(x.st) && prevStatus.get(x.id) !== x.st) changed.push({g, x});
  }));
  prevStatus = next;
  if (!notify || !canNotify()) return;
  changed.forEach(({g, x}) => {
    // tag が同じ通知は置き換わる。renotify がないと、置き換えのときにバナーも音も出ない。
    const title = `${LABEL[x.st]}: ${x.sum || g.ws}`;
    const opts = {body: x.now || x.p || "", tag: x.id, renotify: true, data: {pane: x.id}};
    // クリックは sw.js が受けてペインに移動する。Service Worker が使えないときだけページで受ける。
    if (swReg) { swReg.showNotification(title, opts); return; }
    const n = new Notification(title, opts);
    n.onclick = () => { focusPane(x.id); n.close(); };
  });
}

// swReg は通知を出す Service Worker の登録。登録できなければ null のまま。
let swReg = null;
if ("serviceWorker" in navigator) {
  navigator.serviceWorker.register("sw.js")
    .then(() => navigator.serviceWorker.ready)
    .then(reg => { swReg = reg; })
    .catch(() => {});
}

// favicon に返事待ちと完了の件数を出す。返事待ちがあれば赤、完了だけなら青。
// 件数が 0 のときは杖のアイコン（favicon.svg）に戻す。
let faviconKey = "";
function updateFavicon(c) {
  const n = c.wait + c.done;
  const key = n ? `${n}:${c.wait > 0}` : "";
  if (key === faviconKey) return;
  faviconKey = key;
  let href = "favicon.svg";
  if (n) {
    const cv = document.createElement("canvas");
    cv.width = cv.height = 32;
    const g = cv.getContext("2d");
    g.fillStyle = c.wait ? "#a8321f" : "#2c5596";
    g.beginPath(); g.arc(16, 16, 16, 0, Math.PI * 2); g.fill();
    g.fillStyle = "#fff";
    g.font = `bold ${n > 9 ? 16 : 20}px system-ui, sans-serif`;
    g.textAlign = "center"; g.textBaseline = "middle";
    g.fillText(n > 99 ? "99+" : String(n), 16, 17);
    href = cv.toDataURL("image/png");
  }
  document.getElementById("favicon").href = href;
}

function render() {
  const c = counts();
  const total = Object.values(c).reduce((a, b) => a + b, 0);
  patch(document.getElementById("filters"), ORDER.map(st => `
    <button type="button" class="chip" data-st="${st}" aria-pressed="${active.has(st)}">
      ${icon(st)}${LABEL[st]}<span class="cnt">${c[st]}</span>
    </button>`).join(""));
  document.getElementById("reset").hidden = active.size === ORDER.length;

  const groups = arrange(data.map(g => ({ws: g.ws, s: g.s.filter(x => active.has(x.st))})).filter(g => g.s.length));
  const shown = groups.reduce((a, g) => a + g.s.length, 0);
  const upd = document.getElementById("upd");
  upd.textContent = headerText(shown, total);
  upd.classList.toggle("err", status === "error" || status === "stale" || !!notice);
  upd.title = status === "stale" ? herdrError : "";
  const waiting = c.wait + c.done;
  document.title = waiting ? `(${waiting}) hitsujiban` : "hitsujiban";
  updateFavicon(c);
  document.getElementById("notify").setAttribute("aria-pressed", String(notify && canNotify()));

  const none = document.getElementById("none");
  none.hidden = shown > 0 || !updatedAt;
  none.textContent = total ? "選んだ状態のセッションはありません" : "Claude Code のセッションはありません";

  const board = document.getElementById("card");
  const scroll = board.scrollLeft;
  patch(board, groups.map(g => `
    <section class="col"><h2 class="bal"><span>${fence}${esc(g.ws)}</span> <span class="n">${g.s.length}</span></h2>
    ${g.s.map(x => `
      <div class="card is-${x.st}" data-go="${esc(x.id)}" tabindex="0">
        ${endHtml(x)}
        ${badge(x)}
        <div class="sum bal">${sumHtml(x)}</div>
        <div class="now"><span class="lbl">最新の状況</span>${nowHtml(x)}</div>
        ${x.p ? `<div class="prompt" title="${esc(x.p)}"><span class="plbl">最新のプロンプト</span><div class="ptext">${timeHtml(x)}${esc(x.p)}</div></div>` : ""}
        <div class="meta">${prHtml(x)}</div>
      </div>`).join("")}
    </section>`).join(""));
  board.scrollLeft = scroll;

  patch(document.getElementById("list"), shown ? `
    <table>
      <thead><tr><th>状態</th><th>見出し</th><th>最新の状況</th><th>最新のプロンプト</th><th>PR</th><th aria-label="終了"></th></tr></thead>
      <tbody>
      ${groups.map(g => `
        <tr class="ws"><th colspan="6">${fence}${esc(g.ws)} <span class="n">${g.s.length}</span></th></tr>
        ${g.s.map(x => `
          <tr class="row is-${x.st}" data-go="${esc(x.id)}" tabindex="0">
            <td class="st">${badge(x)}</td>
            <td class="sum bal">${sumHtml(x)}</td>
            <td class="nowc" title="${esc(x.now || "")}"><span class="two">${nowHtml(x)}</span></td>
            <td class="prompt" title="${esc(x.p || "")}"><span class="one">${timeHtml(x)}${esc(x.p || "")}</span></td>
            <td class="pr">${prHtml(x)}</td>
            <td class="act">${endHtml(x)}</td>
          </tr>`).join("")}`).join("")}
      </tbody>
    </table>` : "");

  board.hidden = view !== "card" || !shown;
  document.getElementById("list").hidden = view !== "list" || !shown;
  document.querySelectorAll("[data-view]").forEach(b => b.setAttribute("aria-pressed", String(b.dataset.view === view)));
  document.querySelectorAll("[data-sort]").forEach(b => b.setAttribute("aria-pressed", String(b.dataset.sort === sort)));
}

async function refresh() {
  try {
    const res = await fetch("/api/sessions", {cache: "no-store"});
    if (!res.ok) throw new Error(String(res.status));
    const body = await res.json();
    data = toView(body);
    updatedAt = body.updated_at ? new Date(body.updated_at) : null;
    herdrError = body.herdr_error || "";
    status = herdrError ? "stale" : "ok";
    notifyChanges();
  } catch (_) {
    status = "error";
  }
  render();
}

let noticeTimer = 0;
function showNotice(msg) {
  notice = msg;
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => { notice = ""; render(); }, 5000);
  render();
}

async function focusPane(id) {
  try {
    const res = await fetch(`/api/sessions/${encodeURIComponent(id)}/focus`, {method: "POST"});
    if (!res.ok) throw new Error(String(res.status));
  } catch (_) {
    showNotice("ペインに移動できませんでした");
  }
}

// セッションの終了。確認ダイアログを開いた時点のセッションを覚えておき、「終了する」で herdr のペインを閉じる。
const endDialog = document.getElementById("end");
let endTarget = null; // {id, sum, st}
function askEnd(id) {
  const x = data.flatMap(g => g.s).find(s => s.id === id);
  if (!x) return;
  endTarget = {id: x.id, sum: x.sum, st: x.st};
  document.getElementById("end-target").innerHTML = `${badge(x)}${sumHtml(x)}`;
  document.getElementById("end-warn").hidden = x.st !== "work";
  document.getElementById("end-ok").disabled = false;
  endDialog.showModal();
}
async function endSession() {
  const t = endTarget;
  if (!t) return;
  const ok = document.getElementById("end-ok");
  ok.disabled = true;
  try {
    const res = await fetch(`/api/sessions/${encodeURIComponent(t.id)}/close`, {method: "POST"});
    if (!res.ok) throw new Error(String(res.status));
    ended.add(t.id);
    data = data.map(g => ({ws: g.ws, s: g.s.filter(x => x.id !== t.id)}));
    endDialog.close();
    showNotice(t.sum ? `「${t.sum}」を終了しました` : "セッションを終了しました");
  } catch (_) {
    endDialog.close();
    showNotice("セッションを終了できませんでした");
  }
}
document.getElementById("end-cancel").addEventListener("click", () => endDialog.close());
document.getElementById("end-ok").addEventListener("click", endSession);
endDialog.addEventListener("close", () => { endTarget = null; });

document.addEventListener("click", e => {
  const eb = e.target.closest("[data-end]");
  if (eb) { askEnd(eb.dataset.end); return; } // カードの中にあるが、ペインには移動しない
  const chip = e.target.closest(".chip");
  if (chip) {
    const st = chip.dataset.st;
    active.has(st) ? active.delete(st) : active.add(st);
    store.set("hitsujiban-filter", [...active]); render(); return;
  }
  if (e.target.closest("#reset")) { active = new Set(ORDER); store.set("hitsujiban-filter", ORDER); render(); return; }
  const vb = e.target.closest("[data-view]");
  if (vb) { view = vb.dataset.view; store.set("hitsujiban-view", view); render(); return; }
  const sb = e.target.closest("[data-sort]");
  if (sb) { sort = sb.dataset.sort; store.set("hitsujiban-sort", sort); render(); return; }
  if (e.target.closest("a.pr")) return; // PR は新しいタブで開くだけで、ペインには移動しない
  const g = e.target.closest("[data-go]");
  if (g) focusPane(g.dataset.go);
});

// 通知を有効にするときは、ボタンを押した操作の中でブラウザに許可を求める。
document.getElementById("notify").addEventListener("click", async () => {
  if (notify && canNotify()) {
    notify = false;
  } else {
    if (!("Notification" in window)) { showNotice("このブラウザは通知に対応していません"); return; }
    if (Notification.permission === "default") await Notification.requestPermission();
    if (Notification.permission !== "granted") { showNotice("ブラウザの設定で通知が許可されていません"); return; }
    notify = true;
  }
  store.set("hitsujiban-notify", notify);
  render();
});

// カードと行は Tab で選び、Enter か Space でペインに移動する。中の PR のリンクは対象外。
document.addEventListener("keydown", e => {
  if (e.key !== "Enter" && e.key !== " ") return;
  if (!(e.target instanceof Element) || !e.target.matches("[data-go]")) return;
  e.preventDefault();
  focusPane(e.target.dataset.go);
});

render();
refresh();
setInterval(refresh, REFRESH_MS);
