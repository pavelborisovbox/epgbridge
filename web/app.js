const state = {
  groups: [],
  channels: [],
  stats: {},
  status: {},
  sources: { playlists: [], epgs: [] },
  publicUrl: "",
  vod: {},
  currentGroup: "",
  selected: new Set(),
  editing: null,
  unmatched: [],
  localBusy: "",
  dragging: false,
};

const ui = {
  btn: "inline-flex items-center justify-center rounded-xl bg-teal-400 px-3.5 py-2 text-sm font-medium text-teal-950 hover:bg-teal-300",
  ghost: "inline-flex items-center justify-center rounded-lg border border-slate-700 px-2 py-1 text-xs text-slate-200 hover:bg-slate-800",
  nav: "rounded-xl px-3 py-2 text-sm text-slate-400 hover:bg-slate-800 hover:text-white",
  navActive: "rounded-xl bg-slate-800 px-3 py-2 text-sm text-white",
  group: "cursor-pointer rounded-xl p-2.5 hover:bg-slate-800/80",
  groupActive: "cursor-pointer rounded-xl bg-slate-800 p-2.5",
  channel: "grid grid-cols-[1.25rem_auto_2.5rem_minmax(0,1fr)_auto] items-center gap-3 rounded-xl border border-transparent bg-slate-950/70 p-3 max-md:grid-cols-[1.25rem_auto_2.5rem_minmax(0,1fr)]",
  channelActive: "grid grid-cols-[1.25rem_auto_2.5rem_minmax(0,1fr)_auto] items-center gap-3 rounded-xl border border-teal-400 bg-slate-950/70 p-3 max-md:grid-cols-[1.25rem_auto_2.5rem_minmax(0,1fr)]",
  handle: "grid h-8 w-5 shrink-0 cursor-grab touch-none place-items-center rounded-md text-slate-500 hover:bg-slate-800 hover:text-slate-200 active:cursor-grabbing",
  handleOff: "invisible pointer-events-none grid h-8 w-5 shrink-0 place-items-center",
  dragging: "opacity-50 ring-2 ring-teal-400 pointer-events-none",
  badge: "rounded-full bg-slate-800 px-2 py-0.5 text-[11px] text-slate-400",
  badgeOk: "rounded-full bg-emerald-400/10 px-2 py-0.5 text-[11px] text-emerald-300",
  badgeWarn: "rounded-full bg-amber-400/10 px-2 py-0.5 text-[11px] text-amber-300",
  editorClosed: "grid gap-4 xl:grid-cols-[17.5rem_minmax(0,1fr)]",
  editorOpen: "grid gap-4 xl:grid-cols-[17.5rem_minmax(0,1fr)_20rem]",
};

const $ = (id) => document.getElementById(id);

function appUrl(path) {
  return new URL(String(path || "").replace(/^\//, ""), document.baseURI).toString();
}

function viewPath() {
  const base = new URL(".", document.baseURI);
  const here = new URL(location.href);
  let rel = here.pathname;
  if (here.pathname.startsWith(base.pathname)) {
    rel = here.pathname.slice(base.pathname.length);
  }
  return rel.replace(/^\/+|\/+$/g, "");
}

function viewHref(view) {
  if (view === "sources") return "sources";
  if (view === "library") return "library";
  if (view === "output") return "output";
  return "./";
}

function lumeBase() {
  const pub = String(state.publicUrl || "").replace(/\/$/, "");
  const local = /^https?:\/\/(127\.0\.0\.1|localhost)(:|\/|$)/i.test(pub);
  const ingress = new URL(".", document.baseURI).pathname !== "/";
  if (pub && !local) return pub;
  if (ingress) return "";
  return pub || location.origin;
}

async function api(path, options = {}) {
  const res = await fetch(appUrl(path), {
    headers: { "Content-Type": "application/json", ...(options.headers || {}) },
    ...options,
  });
  if (res.status === 401) {
    location.href = appUrl("login");
    throw new Error("unauthorized");
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || "request failed");
  return data;
}

function fieldText(el) {
  if (!el) return "";
  return String(("value" in el ? el.value : el.textContent) || "").trim();
}

function selectField(el) {
  if (!el) return;
  el.focus();
  if (typeof el.select === "function") el.select();
  if (typeof el.setSelectionRange === "function") {
    const len = fieldText(el).length;
    try {
      el.setSelectionRange(0, len);
    } catch (err) {
      // Some browsers reject selection range on readonly inputs.
    }
  }
}

function execCopy() {
  try {
    return document.execCommand("copy");
  } catch (err) {
    return false;
  }
}

function copyViaSelection(text) {
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("aria-hidden", "true");
  area.style.position = "fixed";
  area.style.top = "0";
  area.style.left = "0";
  area.style.width = "2em";
  area.style.height = "2em";
  area.style.padding = "0";
  area.style.border = "none";
  area.style.outline = "none";
  area.style.boxShadow = "none";
  area.style.background = "transparent";
  area.style.fontSize = "16px";
  document.body.append(area);
  area.focus();
  area.select();
  area.setSelectionRange(0, text.length);
  const ok = execCopy();
  area.remove();
  return ok;
}

function copyField(el) {
  const value = fieldText(el);
  if (!value || value === "Укажите public_url") {
    return Promise.reject(new Error("Нечего копировать"));
  }
  selectField(el);
  if (execCopy() || copyViaSelection(value)) {
    selectField(el);
    return Promise.resolve();
  }
  if (navigator.clipboard && navigator.clipboard.writeText) {
    return navigator.clipboard.writeText(value);
  }
  selectField(el);
  return Promise.reject(new Error("Ссылка выделена, скопируйте её вручную"));
}

function toast(message) {
  const el = $("toast");
  el.textContent = message;
  el.classList.remove("hidden");
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => el.classList.add("hidden"), 2800);
}

function busy(on, message) {
  state.localBusy = on ? (message || "Обновляю источники…") : "";
  renderJob();
}

function jobActive(status = state.status || {}) {
  return !!(status.epgUpdating || status.playlistUpdating || status.epgStage || status.playlistStage);
}

function currentJob() {
  const s = state.status || {};
  if (s.epgUpdating || s.epgStage) {
    return {
      title: s.epgStage || "Обрабатываю гид",
      detail: s.epgDetail || "Большой XMLTV может обрабатываться несколько минут. Страницу можно не закрывать.",
      percent: Number.isFinite(s.epgPercent) ? s.epgPercent : -1,
    };
  }
  if (s.playlistUpdating || s.playlistStage) {
    return {
      title: s.playlistStage || "Обновляю плейлист",
      detail: s.playlistDetail || "Читаю каналы и собираю выход для Lume.",
      percent: Number.isFinite(s.playlistPercent) ? s.playlistPercent : -1,
    };
  }
  if (state.localBusy) {
    return {
      title: state.localBusy,
      detail: "Дождитесь окончания обработки. Страницу можно не закрывать.",
      percent: -1,
    };
  }
  return null;
}

function renderRebuildBanner() {
  const dirty = !!(state.status && state.status.outputDirty);
  $("rebuildBanner").classList.toggle("hidden", !dirty || jobActive() || !!state.localBusy);
}

function renderJob() {
  const job = currentJob();
  $("jobBanner").classList.toggle("hidden", !job);
  $("busy").classList.toggle("hidden", !job);
  renderRebuildBanner();
  if (!job) return;
  $("jobTitle").textContent = job.title;
  $("jobDetail").textContent = job.detail;
  $("busy").textContent = job.title;
  const bar = $("jobProgress");
  if (job.percent >= 0) {
    bar.value = job.percent;
    $("jobPercent").textContent = `${job.percent}%`;
  } else {
    bar.removeAttribute("value");
    $("jobPercent").textContent = "";
  }
}

async function pollStatus() {
  try {
    const wasActive = jobActive();
    const data = await api("/api/status");
    state.status = data.status || {};
    if (data.stats) state.stats = data.stats;
    if (data.publicUrl) state.publicUrl = data.publicUrl;
    if (data.vod) state.vod = data.vod;
    renderStatus();
    renderJob();
    renderVOD();
    if (wasActive && !jobActive() && !state.localBusy && !state.dragging) {
      await load();
    }
  } catch (err) {
    // Keep the last known status if a poll fails during a long refresh.
  }
  const delay = jobActive() || state.localBusy ? 400 : 2500;
  clearTimeout(pollStatus.timer);
  pollStatus.timer = setTimeout(pollStatus, delay);
}

function viewName() {
  const path = viewPath();
  if (path === "sources" || path.startsWith("sources/")) return "sources";
  if (path === "library" || path.startsWith("library/")) return "library";
  if (path === "output" || path.startsWith("output/") || path === "preview" || path.startsWith("preview/")) return "output";
  return "channels";
}

function applyLibrary(data) {
  state.groups = data.groups || [];
  state.channels = data.channels || [];
  state.stats = data.stats || {};
  state.status = data.status || {};
  state.sources = data.sources || state.sources;
  if (data.publicUrl) state.publicUrl = data.publicUrl;
  const preferred = state.groups.find((g) => g.count > 0) || state.groups[0];
  const current = state.groups.find((g) => g.id === state.currentGroup);
  if (!current && preferred) state.currentGroup = preferred.id;
  if (current && current.count === 0 && preferred && preferred.count > 0) {
    state.currentGroup = preferred.id;
  }
  render();
}

function fmt(ts) {
  if (!ts) return "ещё не было";
  const d = new Date(ts);
  if (Number.isNaN(d.getTime()) || d.getFullYear() < 2000) return "ещё не было";
  return d.toLocaleString("ru-RU");
}

function groupName(id) {
  return (state.groups.find((g) => g.id === id) || {}).name || "Без группы";
}

function playlistName(id) {
  return ((state.sources.playlists || []).find((s) => s.id === id) || {}).name || "";
}

function visibleChannels() {
  const q = $("search").value.trim().toLowerCase();
  return state.channels.filter((ch) => {
    if (q) {
      const hay = `${ch.name} ${ch.sourceName} ${ch.tvgId || ""} ${groupName(ch.groupId)} ${playlistName(ch.playlistId)}`.toLowerCase();
      return hay.includes(q);
    }
    return ch.groupId === state.currentGroup;
  });
}

function syncEditorLayout() {
  const open = !$("inspector").classList.contains("hidden");
  $("editor").className = open ? ui.editorOpen : ui.editorClosed;
}

function setView() {
  const view = viewName();
  $("viewChannels").classList.toggle("hidden", view !== "channels");
  $("viewSources").classList.toggle("hidden", view !== "sources");
  $("viewLibrary").classList.toggle("hidden", view !== "library");
  $("viewOutput").classList.toggle("hidden", view !== "output");
  $("channelActions").classList.toggle("hidden", view !== "channels");
  document.querySelectorAll("nav a[data-view]").forEach((a) => {
    a.className = a.dataset.view === view ? ui.navActive : ui.nav;
  });
  const titles = {
    channels: ["Каналы", "Группы и каналы перетаскиваются за ручку слева. Поиск ищет по всей библиотеке."],
    sources: ["Источники", "Добавьте один или несколько плейлистов и гидов. Ссылки хранятся только на сервере."],
    library: ["Видеотека", "VPortal, Успех ТВ и КиноПаб можно подключить вместе или по отдельности. В Lume используйте Xtream."],
    output: ["Выход для Lume", "Скопируйте ссылки и при необходимости сохраните резервную копию правок."],
  };
  $("pageTitle").textContent = titles[view][0];
  $("pageLead").textContent = titles[view][1];
}

function renderStatus() {
  const s = state.status || {};
  const st = state.stats || {};
  $("sideStats").innerHTML = `
    <div>В Lume: <strong class="text-slate-100">${st.visible || 0}</strong></div>
    <div>Без EPG: <strong class="text-slate-100">${st.unmatched || 0}</strong></div>
    <div>Плейлист: ${fmt(s.playlistOk || s.PlaylistOK)}</div>
    <div>Гид: ${fmt(s.epgOk || s.EPGOK)}</div>
    ${s.playlistError || s.PlaylistError ? `<div class="text-amber-300">Ошибка плейлиста: ${escapeHtml(s.playlistError || s.PlaylistError)}</div>` : ""}
    ${s.epgError || s.EPGError ? `<div class="text-amber-300">Ошибка гида: ${escapeHtml(s.epgError || s.EPGError)}</div>` : ""}
    ${s.epgUpdating ? `<div class="text-teal-300">Гид обрабатывается…</div>` : ""}
    ${s.playlistUpdating ? `<div class="text-teal-300">Плейлист обновляется…</div>` : ""}
  `;
}

function dragHandle(enabled) {
  const handle = document.createElement("button");
  handle.type = "button";
  handle.dataset.dragHandle = "1";
  handle.className = enabled ? ui.handle : ui.handleOff;
  handle.setAttribute("aria-label", "Перетащить");
  handle.innerHTML = `<svg viewBox="0 0 16 16" class="h-4 w-4 fill-current" aria-hidden="true"><circle cx="5" cy="3.5" r="1.2"></circle><circle cx="11" cy="3.5" r="1.2"></circle><circle cx="5" cy="8" r="1.2"></circle><circle cx="11" cy="8" r="1.2"></circle><circle cx="5" cy="12.5" r="1.2"></circle><circle cx="11" cy="12.5" r="1.2"></circle></svg>`;
  handle.addEventListener("click", (ev) => ev.stopPropagation());
  return handle;
}

function renderGroups() {
  const list = $("groupList");
  list.innerHTML = "";
  state.groups.forEach((g) => {
    const li = document.createElement("li");
    li.className = g.id === state.currentGroup ? ui.groupActive : ui.group;
    li.dataset.groupId = g.id;
    const head = document.createElement("div");
    head.className = "flex items-start gap-2";
    const title = document.createElement("div");
    title.className = "min-w-0 flex-1";
    title.innerHTML = `<div class="text-sm">${escapeHtml(g.name)}${g.hidden ? " · скрыта" : ""}</div><div class="mt-0.5 text-xs text-slate-400">${g.visible} из ${g.count}</div>`;
    head.append(dragHandle(true), title);
    const actions = document.createElement("div");
    actions.className = "mt-2 flex flex-wrap gap-1.5 pl-7";
    actions.append(
      btn(g.hidden ? "Показать" : "Скрыть", () => groupAction({ action: "hide", id: g.id, hidden: !g.hidden })),
      btn("Имя", () => {
        const name = prompt("Новое имя группы", g.name);
        if (name) groupAction({ action: "rename", id: g.id, name });
      }),
    );
    if (g.id !== "ungrouped") {
      actions.append(btn("Удалить", () => {
        if (confirm(`Удалить группу «${g.name}»? Каналы перейдут в «Без группы».`)) {
          groupAction({ action: "delete", id: g.id });
        }
      }));
    }
    li.append(head, actions);
    li.addEventListener("click", (ev) => {
      if (ev.target.closest("button") || state.dragging || state.ignoreClick) return;
      state.currentGroup = g.id;
      render();
    });
    list.append(li);
  });
  bindSortable(list, "[data-group-id]", saveGroupOrder);
  fillGroupSelects();
}

function fillGroupSelects() {
  ["bulkGroup", "editGroup"].forEach((id) => {
    const select = $(id);
    const current = select.value;
    select.innerHTML = "";
    state.groups.forEach((g) => select.append(new Option(g.name, g.id)));
    if ([...select.options].some((o) => o.value === current)) select.value = current;
  });
}

function btn(label, onClick) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = ui.ghost;
  b.textContent = label;
  b.addEventListener("click", (ev) => {
    ev.stopPropagation();
    onClick();
  });
  return b;
}

function renderChannels() {
  const group = state.groups.find((g) => g.id === state.currentGroup);
  const q = $("search").value.trim();
  $("groupTitle").textContent = q ? "Результаты поиска" : (group ? group.name : "Каналы");
  const items = visibleChannels();
  $("groupMeta").textContent = channelCountLabel(items.length);
  $("selectedCount").textContent = state.selected.size ? `Выбрано ${state.selected.size}` : "Ничего не выбрано";
  $("emptyChannels").classList.toggle("hidden", state.channels.length > 0);
  const list = $("channelList");
  list.innerHTML = "";
  items.forEach((ch) => {
    const row = document.createElement("div");
    const active = state.editing && state.editing.key === ch.key;
    row.className = (active ? ui.channelActive : ui.channel) + (ch.hidden || !ch.available ? " opacity-60" : "");
    row.dataset.channelKey = ch.key;
    const check = document.createElement("input");
    check.type = "checkbox";
    check.className = "rounded border-slate-600 bg-slate-950";
    check.checked = state.selected.has(ch.key);
    check.addEventListener("change", () => {
      if (check.checked) state.selected.add(ch.key);
      else state.selected.delete(ch.key);
      renderChannels();
    });
    const logo = document.createElement("img");
    logo.alt = "";
    logo.className = "h-10 w-10 rounded-lg bg-slate-950 object-contain";
    logo.src = appUrl("logo/" + encodeURIComponent(ch.key));
    logo.addEventListener("error", () => {
      const fallback = document.createElement("div");
      fallback.className = "grid h-10 w-10 place-items-center rounded-lg bg-slate-950 text-xs text-slate-400";
      fallback.textContent = (ch.name || "?").slice(0, 1);
      logo.replaceWith(fallback);
    });
    const info = document.createElement("div");
    info.className = "min-w-0";
    const badges = [];
    if (!ch.tvgId) badges.push(`<span class="${ui.badgeWarn}">нет EPG</span>`);
    else badges.push(`<span class="${ui.badgeOk}">есть EPG</span>`);
    if (ch.epgMode === "manual") badges.push(`<span class="${ui.badge}">ручная привязка</span>`);
    if (ch.isNew) badges.push(`<span class="${ui.badge}">новый</span>`);
    if (ch.archive) badges.push(`<span class="${ui.badge}">архив ${escapeHtml(ch.tvgRec)}д</span>`);
    if (ch.hidden) badges.push(`<span class="${ui.badge}">скрыт</span>`);
    if (!ch.available) badges.push(`<span class="${ui.badgeWarn}">нет у провайдера</span>`);
    if (ch.number) badges.push(`<span class="${ui.badge}">№ ${ch.number}</span>`);
    const extra = playlistName(ch.playlistId);
    info.innerHTML = `<strong class="block truncate">${escapeHtml(ch.name)}</strong><div class="truncate text-xs text-slate-400">${escapeHtml(groupName(ch.groupId))}${extra ? " · " + escapeHtml(extra) : ""}${ch.tvgId ? " · " + escapeHtml(ch.tvgId) : ""}</div><div class="mt-1.5 flex flex-wrap gap-1.5">${badges.join("")}</div>`;
    const actions = document.createElement("div");
    actions.className = "flex flex-wrap gap-1.5 max-md:col-span-full";
    actions.append(
      btn(ch.hidden ? "Показать" : "Скрыть", () => saveChannel({ key: ch.key, hidden: !ch.hidden })),
      btn("Править", () => openEditor(ch)),
    );
    row.append(dragHandle(!q), check, logo, info, actions);
    row.addEventListener("click", (ev) => {
      if (ev.target.closest("button, input") || state.dragging || state.ignoreClick) return;
      openEditor(ch);
    });
    list.append(row);
  });
  if (!q) bindSortable(list, "[data-channel-key]", saveChannelOrder);
}

function renderSources() {
  renderSourceList("playlistList", state.sources.playlists || [], "playlist");
  renderSourceList("epgList", state.sources.epgs || [], "epg");
}

function renderSourceList(id, items, kind) {
  const root = $(id);
  root.innerHTML = "";
  if (!items.length) {
    root.innerHTML = `<p class="text-sm text-slate-400">Пока ничего не добавлено.</p>`;
    return;
  }
  items.forEach((src) => {
    const card = document.createElement("div");
    card.className = "rounded-xl bg-slate-950/70 p-3";
    card.innerHTML = `
      <div class="flex items-start justify-between gap-2"><strong>${escapeHtml(src.name)}</strong><span class="${src.enabled ? ui.badgeOk : ui.badge}">${src.enabled ? "включён" : "выключен"}</span></div>
      <div class="mt-1 text-sm text-slate-400">${escapeHtml(src.maskedUrl || "")}</div>
      <div class="text-sm text-slate-400">${src.lastError ? "Ошибка: " + escapeHtml(src.lastError) : "Обновлён: " + fmt(src.lastOk)}</div>
    `;
    const actions = document.createElement("div");
    actions.className = "mt-2 flex flex-wrap gap-1.5";
    actions.append(
      btn(src.enabled ? "Выключить" : "Включить", () => updateSource({ kind, id: src.id, enabled: !src.enabled })),
      btn("Переименовать", () => {
        const name = prompt("Новое название", src.name);
        if (name) updateSource({ kind, id: src.id, name });
      }),
      btn("Заменить URL", () => {
        const url = prompt("Новый URL");
        if (url) updateSource({ kind, id: src.id, url });
      }),
      btn("Удалить", () => {
        if (confirm(`Удалить «${src.name}»?`)) deleteSource(kind, src.id);
      }),
    );
    card.append(actions);
    root.append(card);
  });
}

function renderOutput() {
  const st = state.stats || {};
  $("cards").innerHTML = [
    ["Уйдёт в Lume", st.visible || 0],
    ["Скрыто", st.hidden || 0],
    ["Без EPG", st.unmatched || 0],
    ["С EPG", st.matched || 0],
    ["Новые", st.new || 0],
    ["С архивом", st.archive || 0],
  ].map(([title, value]) => `<div class="rounded-2xl border border-slate-800 bg-slate-900 p-4"><span class="text-sm text-slate-400">${title}</span><strong class="mt-1 block text-3xl font-semibold">${value}</strong></div>`).join("");
  const base = lumeBase();
  $("m3uUrl").value = base ? base + "/playlist.m3u" : "Укажите public_url";
  $("epgUrl").value = base ? base + "/epg.xml.gz" : "Укажите public_url";
  $("publicUrlHint").classList.toggle("hidden", !!base);
  const vod = state.vod || {};
  $("xtreamUrl").value = base || "Укажите public_url";
  $("xtreamUser").value = vod.xtreamUsername || "portal";
  $("xtreamPass").value = vod.xtreamPassword || "";
}

function render() {
  if (state.dragging) return;
  setView();
  renderStatus();
  renderGroups();
  renderChannels();
  renderSources();
  renderVOD();
  renderOutput();
  renderJob();
  renderRebuildBanner();
  syncEditorLayout();
}

async function load() {
  applyLibrary(await api("/api/library"));
}

async function groupAction(body) {
  applyLibrary(await api("/api/groups", { method: "POST", body: JSON.stringify(body) }));
}

function scrollBox(node) {
  let current = node.parentElement;
  while (current) {
    const overflow = getComputedStyle(current).overflowY;
    if (overflow === "auto" || overflow === "scroll") return current;
    current = current.parentElement;
  }
  return null;
}

function bindSortable(list, selector, onCommit) {
  list.querySelectorAll(selector).forEach((item) => {
    const handle = item.querySelector("[data-drag-handle]");
    if (!handle || handle.classList.contains("invisible")) return;
    handle.addEventListener("pointerdown", (ev) => {
      if (ev.button !== 0) return;
      ev.preventDefault();
      ev.stopPropagation();
      const startOrder = [...list.querySelectorAll(selector)].map((el) => el.dataset.groupId || el.dataset.channelKey).join("\n");
      state.dragging = true;
      item.classList.add(...ui.dragging.split(" "));
      document.body.classList.add("select-none");
      try { handle.setPointerCapture(ev.pointerId); } catch (err) {}

      const onMove = (moveEv) => {
        const box = scrollBox(list);
        if (box) {
          const rect = box.getBoundingClientRect();
          if (moveEv.clientY < rect.top + 36) box.scrollTop -= 18;
          if (moveEv.clientY > rect.bottom - 36) box.scrollTop += 18;
        }
        const under = document.elementFromPoint(moveEv.clientX, moveEv.clientY);
        const target = under && under.closest(selector);
        if (!target || target === item || target.parentElement !== list) return;
        const rect = target.getBoundingClientRect();
        const after = moveEv.clientY > rect.top + rect.height / 2;
        list.insertBefore(item, after ? target.nextSibling : target);
      };

      const onUp = async () => {
        try { handle.releasePointerCapture(ev.pointerId); } catch (err) {}
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onUp);
        window.removeEventListener("pointercancel", onUp);
        item.classList.remove(...ui.dragging.split(" "));
        document.body.classList.remove("select-none");
        state.dragging = false;
        state.ignoreClick = true;
        setTimeout(() => { state.ignoreClick = false; }, 80);
        const nextOrder = [...list.querySelectorAll(selector)].map((el) => el.dataset.groupId || el.dataset.channelKey).join("\n");
        if (nextOrder === startOrder) {
          render();
          return;
        }
        try {
          await onCommit();
        } catch (err) {
          toast(err.message);
          await load();
        }
      };

      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onUp);
      window.addEventListener("pointercancel", onUp);
    });
  });
}

async function saveGroupOrder() {
  const ids = [...$("groupList").querySelectorAll("[data-group-id]")].map((el) => el.dataset.groupId);
  applyLibrary(await api("/api/groups/reorder", { method: "POST", body: JSON.stringify({ ids }) }));
}

async function saveChannelOrder() {
  const keys = [...$("channelList").querySelectorAll("[data-channel-key]")].map((el) => el.dataset.channelKey);
  applyLibrary(await api("/api/channels/reorder", {
    method: "POST",
    body: JSON.stringify({ groupId: state.currentGroup, keys }),
  }));
}

async function saveChannel(body) {
  applyLibrary(await api("/api/channel", { method: "POST", body: JSON.stringify(body) }));
}

async function bulk(action, extra = {}) {
  const keys = [...state.selected];
  if (!keys.length) return toast("Сначала отметьте каналы");
  applyLibrary(await api("/api/channels/bulk", {
    method: "POST",
    body: JSON.stringify({ keys, action, ...extra }),
  }));
}

function openEditor(ch) {
  state.editing = ch;
  $("inspector").classList.remove("hidden");
  $("editTitle").textContent = ch.sourceName;
  $("editName").value = ch.name;
  $("editGroup").value = ch.groupId;
  $("editNumber").value = ch.number || "";
  $("editLogo").value = ch.logoOverride ? (ch.logo || "") : "";
  $("editHidden").checked = !!ch.hidden;
  $("editEPG").textContent = ch.tvgId ? `${ch.tvgId} (${ch.epgMode || "авто"})` : "нет";
  $("epgSearch").value = ch.name;
  $("epgResults").innerHTML = "";
  searchEPG();
  renderChannels();
  syncEditorLayout();
}

async function searchEPG() {
  const q = $("epgSearch").value.trim();
  if (!q) return;
  const data = await api("/api/epg-channels?q=" + encodeURIComponent(q));
  const list = $("epgResults");
  list.innerHTML = "";
  (data.channels || []).forEach((ch) => {
    const li = document.createElement("li");
    li.className = "cursor-pointer rounded-lg px-2 py-1.5 text-sm text-slate-300 hover:bg-slate-800";
    li.textContent = `${ch.names[0] || ch.id} · ${ch.id}`;
    li.addEventListener("click", async () => {
      await saveChannel({ key: state.editing.key, tvgId: ch.id });
      openEditor(state.channels.find((item) => item.key === state.editing.key) || state.editing);
    });
    list.append(li);
  });
}

function showMatch(data) {
  const match = data.match || {};
  state.unmatched = match.unmatchedNames || [];
  $("matchSummary").textContent = `Сопоставлено: ${match.matched || 0}. Без пары: ${match.unmatched || 0}. Пропущено: ${match.skipped || 0}.`;
  renderUnmatched();
  $("matchDialog").showModal();
}

function renderUnmatched() {
  const q = $("unmatchedSearch").value.trim().toLowerCase();
  const list = $("unmatchedList");
  list.innerHTML = "";
  state.unmatched.filter((name) => !q || name.toLowerCase().includes(q)).forEach((name) => {
    const li = document.createElement("li");
    li.className = "cursor-pointer border-b border-slate-800 py-2 text-sm hover:text-teal-300";
    li.textContent = name;
    li.addEventListener("click", () => {
      $("search").value = name;
      $("matchDialog").close();
      render();
    });
    list.append(li);
  });
}

async function updateSource(body) {
  busy(true, body.kind === "epg" ? "Обновляю гид…" : "Обновляю источник…");
  try {
    applyLibrary(await api("/api/sources/update", { method: "POST", body: JSON.stringify(body) }));
    toast("Источник обновлён");
  } catch (err) {
    toast(err.message);
  } finally {
    busy(false);
  }
}

async function deleteSource(kind, id) {
  busy(true, kind === "epg" ? "Удаляю гид и пересобираю выход…" : "Удаляю источник…");
  try {
    applyLibrary(await api("/api/sources/delete", { method: "POST", body: JSON.stringify({ kind, id }) }));
    toast("Источник удалён");
  } catch (err) {
    toast(err.message);
  } finally {
    busy(false);
  }
}

function channelCountLabel(n) {
  const mod10 = n % 10;
  const mod100 = n % 100;
  if (mod10 === 1 && mod100 !== 11) return `${n} канал`;
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return `${n} канала`;
  return `${n} каналов`;
}

function escapeHtml(s) {
  return String(s || "").replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

$("search").addEventListener("input", renderChannels);
$("addGroup").addEventListener("click", async () => {
  const name = prompt("Имя новой группы");
  if (name) applyLibrary(await api("/api/groups", { method: "POST", body: JSON.stringify({ action: "create", name }) }));
});
$("selectGroup").addEventListener("click", () => {
  state.channels.filter((ch) => ch.groupId === state.currentGroup).forEach((ch) => state.selected.add(ch.key));
  renderChannels();
});
$("selectSearch").addEventListener("click", () => {
  visibleChannels().forEach((ch) => state.selected.add(ch.key));
  renderChannels();
});
$("clearSelect").addEventListener("click", () => {
  state.selected.clear();
  renderChannels();
});
$("bulkMove").addEventListener("click", () => bulk("move", { groupId: $("bulkGroup").value }));
$("bulkHide").addEventListener("click", () => bulk("hide"));
$("bulkShow").addEventListener("click", () => bulk("show"));
$("bulkResetEPG").addEventListener("click", () => bulk("resetEPG"));
$("bulkResetName").addEventListener("click", () => bulk("resetName"));
$("bulkResetLogo").addEventListener("click", () => bulk("resetLogo"));
$("bulkResetNumber").addEventListener("click", () => bulk("resetNumber"));
$("bulkMatch").addEventListener("click", async () => {
  if (!state.selected.size) return toast("Сначала отметьте каналы");
  const data = await api("/api/match", { method: "POST", body: JSON.stringify({ keys: [...state.selected], mode: "unmatched" }) });
  applyLibrary(data);
  showMatch(data);
});
$("matchMissing").addEventListener("click", async () => {
  const data = await api("/api/match", { method: "POST", body: JSON.stringify({ mode: "unmatched" }) });
  applyLibrary(data);
  showMatch(data);
});
$("matchAuto").addEventListener("click", async () => {
  const data = await api("/api/match", { method: "POST", body: JSON.stringify({ mode: "auto" }) });
  applyLibrary(data);
  showMatch(data);
});
$("autoNumber").addEventListener("click", async () => {
  applyLibrary(await api("/api/autonumber", {
    method: "POST",
    body: JSON.stringify({ overwriteManual: $("overwriteNumbers").checked }),
  }));
});
$("epgSearch").addEventListener("input", () => {
  clearTimeout(searchEPG.timer);
  searchEPG.timer = setTimeout(searchEPG, 200);
});
$("clearEPG").addEventListener("click", async () => {
  await saveChannel({ key: state.editing.key, tvgId: "" });
  $("inspector").classList.add("hidden");
  state.editing = null;
  syncEditorLayout();
});
$("saveChannel").addEventListener("click", async () => {
  const number = $("editNumber").value.trim();
  const body = {
    key: state.editing.key,
    name: $("editName").value,
    groupId: $("editGroup").value,
    hidden: $("editHidden").checked,
    logo: $("editLogo").value,
  };
  if (number === "") body.clearNumber = true;
  else body.number = Number(number);
  await saveChannel(body);
  toast("Канал сохранён");
});
$("closeInspector").addEventListener("click", () => {
  $("inspector").classList.add("hidden");
  state.editing = null;
  renderChannels();
  syncEditorLayout();
});
$("unmatchedSearch").addEventListener("input", renderUnmatched);

async function submitSource(form, kind) {
  const data = new FormData(form);
  busy(true, kind === "epg" ? "Скачиваю и обрабатываю гид…" : "Скачиваю плейлист…");
  try {
    applyLibrary(await api("/api/sources", {
      method: "POST",
      body: JSON.stringify({ kind, name: data.get("name"), url: data.get("url") }),
    }));
    form.reset();
    toast(kind === "playlist" ? "Плейлист добавлен" : "Гид добавлен");
  } catch (err) {
    toast(err.message);
    await load();
  } finally {
    busy(false);
  }
}

$("playlistForm").addEventListener("submit", (ev) => {
  ev.preventDefault();
  submitSource(ev.target, "playlist");
});
$("epgForm").addEventListener("submit", (ev) => {
  ev.preventDefault();
  submitSource(ev.target, "epg");
});
$("refreshPlaylists").addEventListener("click", async () => {
  busy(true, "Обновляю плейлисты…");
  try {
    applyLibrary(await api("/api/refresh/playlist", { method: "POST", body: "{}" }));
    toast("Плейлисты обновлены");
  } catch (err) {
    toast(err.message);
  } finally {
    busy(false);
  }
});
$("refreshEPG").addEventListener("click", async () => {
  busy(true, "Скачиваю и обрабатываю гид…");
  try {
    applyLibrary(await api("/api/refresh/epg", { method: "POST", body: "{}" }));
    toast("Гид обновлён");
  } catch (err) {
    toast(err.message);
  } finally {
    busy(false);
  }
});
document.querySelectorAll("[data-copy]").forEach((btnEl) => {
  btnEl.addEventListener("click", () => {
    copyField($(btnEl.dataset.copy)).then(
      () => toast("Скопировано"),
      (err) => toast(err.message || "Не удалось скопировать"),
    );
  });
});
$("rebuildOutput").addEventListener("click", async () => {
  try {
    applyLibrary(await api("/api/rebuild", { method: "POST", body: "{}" }));
  } catch (err) {
    toast(err.message);
  }
});
$("restoreForm").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const file = $("restoreFile").files[0];
  if (!file) return;
  $("restoreStatus").textContent = "Загрузка…";
  try {
    applyLibrary(await api("/api/backup", { method: "POST", headers: { "Content-Type": "application/json" }, body: await file.text() }));
    $("restoreStatus").textContent = "Библиотека восстановлена.";
  } catch (err) {
    $("restoreStatus").textContent = err.message;
  }
});

document.querySelectorAll("nav a[data-view], #emptyChannels a").forEach((a) => {
  a.addEventListener("click", (ev) => {
    ev.preventDefault();
    history.pushState({}, "", appUrl(viewHref(a.dataset.view)));
    render();
  });
});
window.addEventListener("popstate", render);

function renderVOD() {
  const vod = state.vod || {};
  const cards = $("vodCards");
  if (!cards) return;
  const u = vod.uspeh;
  const status = $("uspehState");
  status.className = u?.error ? "text-sm text-rose-300" : "text-sm text-slate-400";
  status.textContent = vod.uspehEnabled === false ? "Успех ТВ отключён. Обновление приостановлено."
    : !u ? "Фильмы и сериалы появятся в Xtream после синхронизации."
    : u.error ? `Успех ТВ: ${u.error}`
    : u.updating ? "Успех ТВ: загружаю видеотеку…"
    : `Успех ТВ: фильмов — ${u.movies}, сериалов — ${u.series}.`;
  const kp = vod.kinopub;
  const kinoStatus = $("kinopubState");
  kinoStatus.className = kp?.error ? "text-sm text-rose-300" : "text-sm text-slate-400";
  kinoStatus.textContent = vod.kinopubEnabled === false ? "КиноПаб отключён. Обновление приостановлено."
    : !kp ? "Фильмы и сериалы появятся в Xtream после синхронизации."
    : kp.error ? `КиноПаб: ${kp.error}`
    : kp.updating ? "КиноПаб: загружаю каталог…"
    : `КиноПаб: фильмов — ${kp.movies}, сериалов — ${kp.series}.`;
  cards.innerHTML = [
    ["Фильмы", vod.movies || 0],
    ["Сериалы", vod.series || 0],
    ["Каталог", vod.updating ? "обновляется" : (vod.ready ? "готов" : "нет")],
  ].map(([title, value]) => `<div class="rounded-2xl border border-slate-800 bg-slate-900 p-4"><span class="text-sm text-slate-400">${title}</span><strong class="mt-1 block text-3xl font-semibold">${value}</strong></div>`).join("");
}

function setSourceFieldsVisible(source, visible) {
  const fields = $(source + "Fields");
  if (!fields) return;
  fields.classList.toggle("hidden", !visible);
  fields.classList.toggle("grid", !!visible);
}

function renderSourceSwitch(source, configured, enabled) {
  const input = $(source + "Enabled");
  input.dataset.configured = configured ? "1" : "";
  const on = configured ? !!enabled : false;
  input.checked = on;
  input.disabled = false;
  $(source + "SwitchState").textContent = !configured ? "Не настроен" : on ? "Включён" : "Отключён";
  setSourceFieldsVisible(source, on);
}

for (const source of ["portal", "uspeh", "kinopub"]) {
  const input = $(source + "Enabled");
  input.addEventListener("change", async () => {
    const enabled = input.checked;
    setSourceFieldsVisible(source, enabled);
    if (input.dataset.configured !== "1") {
      $(source + "SwitchState").textContent = enabled ? "Настройка" : "Не настроен";
      return;
    }
    input.disabled = true;
    $(source + "SwitchState").textContent = "Сохранение…";
    try {
      const data = await api("/api/settings", {
        method: "POST",
        body: JSON.stringify({ [input.id]: enabled }),
      });
      const configured = source === "portal" ? data.portalConfigured : source === "uspeh" ? data.uspehSet : data.kinopubSet;
      renderSourceSwitch(source, configured, data[input.id]);
      pollStatus();
    } catch (err) {
      renderSourceSwitch(source, true, !enabled);
      toast(err.message || "Не удалось переключить источник.");
    }
  });
}

function applySettingsView(data) {
  $("publicUrl").value = data.publicUrl || "";
  $("xtreamUsername").value = data.xtreamUsername || "";
  $("xtreamPassword").placeholder = data.xtreamSet ? "пароль сохранён, введите новый чтобы заменить" : "пароль Xtream";
  $("kidsEnabled").checked = !!data.kidsEnabled;
  $("kidsSwitchState").textContent = data.kidsEnabled ? "Включён" : "Выключен";
  $("kidsUsername").value = data.kidsUsername || "kids";
  $("kidsPassword").placeholder = data.kidsPasswordSet ? "отдельный пароль сохранён" : "совпадает с Xtream";
  $("kidsMaxAge").value = String(data.kidsMaxAge ?? 12);
  $("kidsTvGroups").value = (data.kidsTvGroups || []).join(", ");
  loadKidsStatus();
  renderSourceSwitch("portal", data.portalConfigured, data.portalEnabled);
  renderSourceSwitch("uspeh", data.uspehSet, data.uspehEnabled);
  renderSourceSwitch("kinopub", data.kinopubSet, data.kinopubEnabled);
  $("portalState").textContent = data.portalConfigured ? "VPortal настроен." : "Портал ещё не задан.";
  $("uspehUrl").value = data.uspehUrl || "";
  $("uspehToken").placeholder = data.uspehSet ? "Токен сохранён, введите новый для замены" : "Токен из личного кабинета";
  $("clearUspehRow").classList.toggle("hidden", !data.uspehSet);
  $("clearUspehRow").classList.toggle("flex", !!data.uspehSet);
  $("kinopubUrl").value = data.kinopubUrl || "";
  $("kinopubClientId").placeholder = data.kinopubClientSet ? "client_id сохранён, введите новый чтобы заменить" : "client_id своего API-клиента";
  $("kinopubClientSecret").placeholder = data.kinopubClientSet ? "секрет сохранён, введите новый чтобы заменить" : "client_secret своего API-клиента";
  $("clearKinopubRow").classList.toggle("hidden", !data.kinopubClientSet && !data.kinopubSet);
  $("clearKinopubRow").classList.toggle("flex", !!(data.kinopubClientSet || data.kinopubSet));
  $("kinopubConnect").disabled = !data.kinopubUrl || !data.kinopubClientSet;
  $("kinopubRefresh").disabled = !data.kinopubSet || !data.kinopubEnabled;
  $("kinopubAutoFresh").checked = !!data.kinopubAutoFresh;
  $("kinopubAuth").textContent = data.kinopubSet ? "КиноПаб подключён." : data.kinopubClientSet ? "Ключи сохранены. Получите код и подтвердите устройство." : "КиноПаб ещё не подключён.";
  $("tmdbApiKey").placeholder = data.tmdbSet ? "ключ сохранён, введите новый чтобы заменить" : "ключ не задан";
  $("imdbApiKey").placeholder = data.imdbSet ? "ключ сохранён, введите новый чтобы заменить" : "ключ не задан";
  $("kinopoiskApiKey").placeholder = data.kinopoiskSet ? "ключ сохранён, введите новый чтобы заменить" : "ключ не задан";
}

function showSettingsError(message) {
  $("settingsError").textContent = message || "";
  $("settingsError").classList.toggle("hidden", !message);
  $("settingsOk").classList.add("hidden");
}

async function loadSettings() {
  applySettingsView(await api("/api/settings"));
}

$("clearUspeh").addEventListener("change", () => {
  $("uspehToken").disabled = $("clearUspeh").checked;
});

let kidsStatusTimer = null;

function formatKidsNextRun(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleString("ru-RU", { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" });
}

function scheduleKidsStatusPoll(active) {
  if (kidsStatusTimer) {
    clearTimeout(kidsStatusTimer);
    kidsStatusTimer = null;
  }
  if (active) {
    kidsStatusTimer = setTimeout(loadKidsStatus, 2000);
  }
}

function renderKidsStatus(st) {
  if (!st || !$("kidsScanStatus")) return;
  const total = st.candidates || 0;
  const checked = st.checked || 0;
  const pct = total > 0 ? Math.round((checked * 100) / total) : 0;
  const parts = [];
  if (st.running && st.scanTotal > 0) {
    const scanPos = st.scanPos || 0;
    const scanPct = Math.round((scanPos * 100) / st.scanTotal);
    parts.push(`Проход: ${scanPos} / ${st.scanTotal} (${scanPct}%)`);
    parts.push(`в кэше: ${checked}`);
  } else {
    parts.push(`Проверено: ${checked} / ${total} (${pct}%)`);
  }
  parts.push(`подходит (до ${st.maxAge}+): ${st.passed || 0}`);
  if (st.running) {
    parts.push(st.currentTitle ? `идёт проверка: ${st.currentTitle}` : "идёт проверка…");
  } else if (st.state === "paused" && st.nextRunAt) {
    parts.push(`пауза по лимиту · следующий запуск: ${formatKidsNextRun(st.nextRunAt)}`);
  } else if (st.state === "done") {
    parts.push("проверка завершена");
  } else if (st.lastError) {
    parts.push(st.lastError);
  }
  $("kidsScanStatus").textContent = parts.join(" · ");
  $("kidsScanBtn").disabled = !!st.running;
  scheduleKidsStatusPoll(!!st.running);
}

async function loadKidsStatus() {
  try {
    renderKidsStatus(await api("/api/kids"));
  } catch {
    scheduleKidsStatusPoll(false);
  }
}

$("kidsEnabled").addEventListener("change", () => {
  $("kidsSwitchState").textContent = $("kidsEnabled").checked ? "Включён" : "Выключен";
});

$("kidsScanBtn").addEventListener("click", async () => {
  try {
    renderKidsStatus(await api("/api/kids", { method: "POST" }));
    toast("Проверка возрастных рейтингов запущена.");
  } catch (err) {
    toast(err.message || "Не удалось запустить проверку.");
  }
});

$("settingsForm").addEventListener("submit", async (event) => {
  event.preventDefault();
  showSettingsError("");
  try {
    const data = await api("/api/settings", {
      method: "POST",
      body: JSON.stringify({
        publicUrl: $("publicUrl").value.trim(),
        xtreamUsername: $("xtreamUsername").value.trim(),
        xtreamPassword: $("xtreamPassword").value.trim(),
        kidsEnabled: $("kidsEnabled").checked,
        kidsUsername: $("kidsUsername").value.trim(),
        kidsPassword: $("kidsPassword").value.trim(),
        kidsMaxAge: Number($("kidsMaxAge").value),
        kidsTvGroups: $("kidsTvGroups").value.split(",").map(s => s.trim()).filter(Boolean),
        portalLink: $("portalLink").value.trim(),
        uspehUrl: $("uspehUrl").value.trim() || undefined,
        uspehToken: $("uspehToken").value.trim(),
        clearUspeh: $("clearUspeh").checked,
        kinopubUrl: $("kinopubUrl").value.trim() || undefined,
        kinopubClientId: $("kinopubClientId").value.trim(),
        kinopubClientSecret: $("kinopubClientSecret").value.trim(),
        kinopubAutoFresh: $("kinopubAutoFresh").checked,
        clearKinopub: $("clearKinopub").checked,
        tmdbApiKey: $("tmdbApiKey").value.trim(),
        imdbApiKey: $("imdbApiKey").value.trim(),
        kinopoiskApiKey: $("kinopoiskApiKey").value.trim(),
        clearTmdb: $("clearTmdb").checked,
        clearImdb: $("clearImdb").checked,
        clearKinopoisk: $("clearKinopoisk").checked,
      }),
    });
    $("xtreamPassword").value = "";
    $("kidsPassword").value = "";
    $("portalLink").value = "";
    $("uspehToken").value = "";
    $("uspehToken").disabled = false;
    $("clearUspeh").checked = false;
    $("kinopubClientId").value = "";
    $("kinopubClientSecret").value = "";
    $("clearKinopub").checked = false;
    $("tmdbApiKey").value = "";
    $("imdbApiKey").value = "";
    $("kinopoiskApiKey").value = "";
    $("clearTmdb").checked = false;
    $("clearImdb").checked = false;
    $("clearKinopoisk").checked = false;
    applySettingsView(data);
    pollStatus();
    $("settingsOk").classList.remove("hidden");
  } catch (err) {
    showSettingsError(err.message || "Не удалось сохранить настройки.");
  }
});

$("checkBtn").addEventListener("click", async () => {
  $("checkBtn").disabled = true;
  showSettingsError("");
  try {
    const data = await api("/api/settings/check", {
      method: "POST",
      body: JSON.stringify({
        tmdbApiKey: $("tmdbApiKey").value.trim(),
        imdbApiKey: $("imdbApiKey").value.trim(),
        kinopoiskApiKey: $("kinopoiskApiKey").value.trim(),
      }),
    });
    [["tmdb", "tmdbCheck"], ["imdb", "imdbCheck"], ["kinopoisk", "kinopoiskCheck"]].forEach(([key, id]) => {
      const result = data[key] || {};
      $(id).textContent = result.message || "не удалось проверить ключ";
      $(id).className = result.ok ? "text-sm text-emerald-300" : "text-sm text-rose-300";
    });
  } catch (err) {
    showSettingsError(err.message || "Не удалось проверить ключи.");
  } finally {
    $("checkBtn").disabled = false;
  }
});

let kinopubPoll = 0;
async function pollKinopubAuth() {
  try {
    const data = await api("/api/kinopub/auth");
    const auth = $("kinopubAuth");
    if (data.connected) {
      auth.className = "text-sm text-emerald-300";
      auth.textContent = "КиноПаб подключён.";
      kinopubPoll = 0;
      await loadSettings();
      pollStatus();
      return;
    }
    if (data.pending && data.userCode) {
      auth.className = "text-sm text-teal-300";
      const uri = data.uri || "";
      auth.replaceChildren();
      const code = document.createElement("strong");
      code.textContent = data.userCode;
      if (uri) {
        auth.append("Откройте ");
        const link = document.createElement("a");
        link.className = "underline";
        link.href = uri;
        link.target = "_blank";
        link.rel = "noreferrer";
        link.textContent = uri;
        auth.append(link, " и введите код ", code, ".");
      } else {
        auth.append("Подтвердите устройство и введите код ", code, ".");
      }
      kinopubPoll = window.setTimeout(pollKinopubAuth, 5000);
      return;
    }
    if (data.error) {
      auth.className = "text-sm text-rose-300";
      auth.textContent = data.error;
    }
  } catch (err) {
    $("kinopubAuth").className = "text-sm text-rose-300";
    $("kinopubAuth").textContent = err.message || "Не удалось проверить авторизацию КиноПаб.";
  }
}

$("kinopubConnect").addEventListener("click", async () => {
  $("kinopubConnect").disabled = true;
  showSettingsError("");
  try {
    await api("/api/kinopub/auth", { method: "POST", body: "{}" });
    await pollKinopubAuth();
  } catch (err) {
    showSettingsError(err.message || "Не удалось получить код КиноПаб.");
  } finally {
    $("kinopubConnect").disabled = false;
  }
});

$("kinopubRefresh").addEventListener("click", async () => {
  $("kinopubRefresh").disabled = true;
  try {
    await api("/api/kinopub/refresh", { method: "POST", body: "{}" });
    toast("Обновление каталога КиноПаб запущено.");
    pollStatus();
  } catch (err) {
    toast(err.message || "Не удалось запустить обновление КиноПаб.");
  } finally {
    $("kinopubRefresh").disabled = false;
  }
});

$("kinopubImportForm").addEventListener("submit", async (event) => {
  event.preventDefault();
  const file = $("kinopubImportFile").files[0];
  if (!file) {
    $("kinopubImportStatus").textContent = "Выберите файл kinopub.json.";
    return;
  }
  $("kinopubImportStatus").textContent = "Загружаю…";
  try {
    const res = await api("/api/kinopub/backup", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: await file.text(),
    });
    $("kinopubImportStatus").textContent = res.topError
      ? `Загружено: ${res.movies} фильмов, ${res.series} сериалов. Новинки и популярное не обновились: ${res.topError}`
      : res.topUpdated
        ? `Загружено: ${res.movies} фильмов, ${res.series} сериалов. Новинки и популярное обновлены.`
        : `Загружено: ${res.movies} фильмов, ${res.series} сериалов.`;
    $("kinopubImportFile").value = "";
    pollStatus();
  } catch (err) {
    $("kinopubImportStatus").textContent = err.message || "Не удалось загрузить kinopub.json.";
  }
});

$("refreshVOD").addEventListener("click", async () => {
  try {
    await api("/api/vod/refresh", { method: "POST", body: "{}" });
    toast("Каталог обновляется");
  } catch (err) {
    toast(err.message);
  }
});

load().catch((err) => {
  $("sideStats").textContent = err.message;
}).finally(() => {
  pollStatus();
  loadSettings().catch(() => showSettingsError("Не удалось загрузить настройки."));
});
