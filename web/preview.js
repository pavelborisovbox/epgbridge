const $ = (id) => document.getElementById(id);

async function api(path, options = {}) {
  const res = await fetch(new URL(String(path).replace(/^\//, ""), document.baseURI), options);
  if (res.status === 401) {
    location.href = new URL("login", document.baseURI);
    throw new Error("unauthorized");
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || "request failed");
  return data;
}

function card(title, value) {
  return `<div class="card"><span>${title}</span><strong>${value}</strong></div>`;
}

async function load() {
  const data = await api("/api/library");
  const st = data.stats || {};
  $("cards").innerHTML = [
    card("Уйдёт в Lume", st.visible || 0),
    card("Скрыто", st.hidden || 0),
    card("Без EPG", st.unmatched || 0),
    card("С EPG", st.matched || 0),
    card("Новые", st.new || 0),
    card("С архивом", st.archive || 0),
  ].join("");
  const base = (data.publicUrl || location.origin).replace(/\/$/, "");
  $("m3uUrl").textContent = base + "/playlist.m3u";
  $("epgUrl").textContent = base + "/epg.xml.gz";
}

document.querySelectorAll("[data-copy]").forEach((btn) => {
  btn.addEventListener("click", async () => {
    const text = $(btn.dataset.copy).textContent;
    await navigator.clipboard.writeText(text);
    btn.textContent = "Скопировано";
    setTimeout(() => { btn.textContent = "Скопировать"; }, 1200);
  });
});

$("restoreForm").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const file = $("restoreFile").files[0];
  if (!file) return;
  $("restoreStatus").textContent = "Загрузка…";
  try {
    const text = await file.text();
    await api("/api/backup", { method: "POST", headers: { "Content-Type": "application/json" }, body: text });
    $("restoreStatus").textContent = "Библиотека восстановлена.";
    await load();
  } catch (err) {
    $("restoreStatus").textContent = err.message;
  }
});

load().catch((err) => {
  $("cards").textContent = err.message;
});
