const reader = document.querySelector("#reader");
if (reader) {
  const prose = document.querySelector("#prose");
  const theme = document.querySelector("#theme");
  const size = document.querySelector("#size");
  const signedIn = reader.dataset.auth === "1";
  const csrf = document.querySelector('meta[name="csrf-token"]')?.content;
  const post = (path, data) => fetch(path, {
    method: "POST", credentials: "same-origin", keepalive: true,
    headers: {"Content-Type": "application/json", "Accept": "application/json", "X-CSRF-TOKEN": csrf},
    body: JSON.stringify(data),
  }).then(r => r.ok).catch(() => false);
  let local = {};
  try { local = JSON.parse(localStorage.getItem("noviman.reader") || "{}") || {}; } catch {}
  theme.value = (signedIn ? reader.dataset.theme : local.theme) || "purple";
  size.value = (signedIn ? reader.dataset.size : local.font_size) || 20;
  function apply() {
    reader.dataset.theme = theme.value;
    prose.style.fontSize = size.value + "px";
  }
  function save() {
    apply();
    const prefs = {theme: theme.value, font_size: Number(size.value)};
    if (signedIn) post("/reader-settings", prefs);
    else { try { localStorage.setItem("noviman.reader", JSON.stringify(prefs)); } catch {} }
  }
  apply();
  theme.addEventListener("change", save);
  size.addEventListener("input", apply);
  size.addEventListener("change", save);
  prose.addEventListener("click", () => reader.classList.toggle("hide-controls"));
  const bar = document.querySelector("#progress");
  let timer, percent = 0, lastSent = -1;
  function send() {
    if (!signedIn || percent <= lastSent) return;
    const sent = percent;
    post("/progress/" + reader.dataset.translation, {percent: sent, position: true, completed: true})
      .then(ok => { if (ok) lastSent = Math.max(lastSent, sent); });
  }
  function progress() {
    const box = prose.getBoundingClientRect();
    percent = Math.min(100, Math.max(0, Math.round(100 * (innerHeight - box.top) / Math.max(1, box.height))));
    bar.value = percent;
    if (signedIn) {
      clearTimeout(timer);
      timer = setTimeout(send, 900);
    }
  }
  addEventListener("scroll", progress, {passive:true});
  addEventListener("resize", progress);
  if (window.ResizeObserver) new ResizeObserver(progress).observe(prose);
  if (signedIn) {
    addEventListener("pagehide", send);
    send();
  }
  progress();
}
