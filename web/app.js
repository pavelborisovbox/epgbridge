const state = {
  groups: [],
  channels: [],
  stats: {},
  status: {},
  sources: { playlists: [], epgs: [] },
  publicUrl: "",
  vod: {},
  kids: null,
  currentGroup: "",
  selected: new Set(),
  editing: null,
  groupsOpen: false,
  unmatched: [],
  localBusy: "",
  dragging: false,
};

const ui = {
  btn: "btn btn-primary",
  ghost: "btn btn-ghost btn-xs border border-base-300",
  nav: "btn btn-ghost btn-sm",
  navActive: "btn btn-sm btn-primary btn-soft",
  group: "group/row flex w-full min-w-0 cursor-pointer items-center gap-2 rounded-field px-2 py-2 transition-colors hover:bg-base-300/50",
  groupActive: "group/row flex w-full min-w-0 cursor-pointer items-center gap-2 rounded-field bg-base-300 px-2 py-2",
  channel: "grid cursor-pointer grid-cols-[1.25rem_1.25rem_2.5rem_minmax(0,1fr)_auto_auto] items-center gap-3 border-b border-base-300/60 px-3 py-2.5 transition-colors hover:bg-base-200/80",
  channelActive: "grid cursor-pointer grid-cols-[1.25rem_1.25rem_2.5rem_minmax(0,1fr)_auto_auto] items-center gap-3 border-b border-base-300/60 bg-base-300/70 px-3 py-2.5",
  handle: "grid h-8 w-5 shrink-0 cursor-grab touch-none place-items-center rounded-md text-base-content/40 hover:bg-base-300 hover:text-base-content active:cursor-grabbing",
  handleOff: "invisible pointer-events-none grid h-8 w-5 shrink-0 place-items-center",
  dragging: "opacity-50 ring-2 ring-primary pointer-events-none",
  badge: "badge badge-ghost badge-sm",
  badgeOk: "badge badge-success badge-soft badge-sm",
  badgeWarn: "badge badge-warning badge-soft badge-sm",
  editorClosed: "grid gap-4 lg:grid-cols-[18rem_minmax(0,1fr)]",
  editorOpen: "grid gap-4 lg:grid-cols-[18rem_minmax(0,1fr)] xl:grid-cols-[18rem_minmax(0,1fr)_22rem]",
  groupPane: "overflow-x-hidden overflow-y-auto rounded-box border border-base-300 bg-base-100 p-3 lg:block lg:max-h-[calc(100vh-10rem)]",
  groupPaneOpen: "fixed inset-x-3 top-28 z-40 max-h-[70vh] overflow-x-hidden overflow-y-auto rounded-box border border-base-300 bg-base-100 p-3 shadow-xl lg:static lg:max-h-[calc(100vh-10rem)]",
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
  const vod = state.vod || {};
  const tmdb = vod.tmdb;
  return !!(status.epgUpdating || status.playlistUpdating || status.epgStage || status.playlistStage
    || vod.portalUpdating || vod.uspeh?.updating || vod.kinopub?.updating
    || state.kids?.running || (tmdb && tmdb.running));
}

function jobPercent(value) {
  return Number.isFinite(value) && value >= 0 ? value : -1;
}

function pauseUntil(iso) {
  const text = formatKidsNextRun(iso);
  return text ? `продолжим в ${text}` : "продолжим позже";
}

function catalogJob(title, item, fallback) {
  const detail = [item?.stage, item?.detail].filter(Boolean).join(" · ") || fallback;
  return { title, detail, percent: jobPercent(item?.percent) };
}

function processJobs() {
  const s = state.status || {};
  const vod = state.vod || {};
  const jobs = [];
  if (s.epgUpdating || s.epgStage) {
    jobs.push({
      title: s.epgStage || "Обрабатываю гид",
      detail: s.epgDetail || "Большой XMLTV может обрабатываться несколько минут. Страницу можно не закрывать.",
      percent: jobPercent(s.epgPercent),
    });
  }
  if (s.playlistUpdating || s.playlistStage) {
    jobs.push({
      title: s.playlistStage || "Обновляю плейлист",
      detail: s.playlistDetail || "Читаю каналы и собираю выход для Lume.",
      percent: jobPercent(s.playlistPercent),
    });
  }
  if (vod.portalUpdating) {
    const stage = vod.stage === "catalog" ? "Разделы" : vod.stage === "connect" ? "Подключение" : vod.stage;
    jobs.push({
      title: "Обновляю VPortal",
      detail: [stage, vod.detail].filter(Boolean).join(" · ") || "Загружаю фильмы и сериалы.",
      percent: jobPercent(vod.percent),
    });
  }
  if (vod.uspeh?.updating) {
    jobs.push(catalogJob("Обновляю Успех ТВ", vod.uspeh, "Загружаю видеотеку."));
  }
  if (vod.kinopub?.updating) {
    jobs.push(catalogJob("Обновляю КиноПаб", vod.kinopub, "Загружаю каталог."));
  }
  const kids = state.kids;
  if (kids?.running) {
    const total = kids.scanTotal || kids.candidates || 0;
    const pos = kids.scanTotal ? (kids.scanPos || 0) : (kids.checked || 0);
    const percent = total > 0 ? Math.round((pos * 100) / total) : -1;
    const count = total > 0 ? `${pos} / ${total}` : "";
    jobs.push({
      title: "Проверяю возраст",
      detail: [count, kids.currentTitle].filter(Boolean).join(" · ") || "Идёт проверка возрастных рейтингов.",
      percent,
    });
  }
  const tmdb = vod.tmdb || {};
  if (tmdb.running) {
    const total = tmdb.total || 0;
    const done = tmdb.done || 0;
    const percent = total > 0 ? Math.round((done * 100) / total) : -1;
    const count = total > 0 ? `${done} / ${total}` : "";
    jobs.push({
      title: "Сопоставляю TMDB",
      detail: [count, tmdb.current].filter(Boolean).join(" · ") || "Готовлю список.",
      percent,
    });
  }
  if (state.localBusy) {
    jobs.push({
      title: state.localBusy,
      detail: "Дождитесь окончания обработки. Страницу можно не закрывать.",
      percent: -1,
    });
  }
  return jobs;
}

function processNotices() {
  const vod = state.vod || {};
  const tmdb = vod.tmdb || {};
  const kids = state.kids || {};
  const notices = [];
  if (tmdb.paused) {
    const title = tmdb.pauseDaily ? "Кинопоиск: дневной лимит" : "TMDB: лимит запросов";
    notices.push(`${title} · ${pauseUntil(tmdb.pausedUntil)}`);
  } else if (tmdb.lastError && !tmdb.running && !tmdb.needKey) {
    notices.push(tmdb.lastError);
  }
  if (kids.kpPaused) notices.push(`Кинопоиск: дневной лимит · ${pauseUntil(kids.nextRunAt)}`);
  if (kids.omdbPaused) notices.push(`OMDb: дневной лимит · ${pauseUntil(kids.nextRunAt)}`);
  if (kids.state === "paused" && kids.lastError && !kids.kpPaused && !kids.omdbPaused) {
    notices.push(`Возраст: ${kids.lastError} · ${pauseUntil(kids.nextRunAt)}`);
  }
  return notices;
}

function processErrors() {
  const s = state.status || {};
  const vod = state.vod || {};
  const errors = [];
  if (s.playlistError || s.PlaylistError) errors.push(`Плейлист: ${s.playlistError || s.PlaylistError}`);
  if (s.epgError || s.EPGError) errors.push(`Гид: ${s.epgError || s.EPGError}`);
  if (vod.error) errors.push(`VPortal: ${vod.error}`);
  if (vod.uspeh?.error) errors.push(`Успех ТВ: ${vod.uspeh.error}`);
  if (vod.kinopub?.error) errors.push(`КиноПаб: ${vod.kinopub.error}`);
  if (state.kids?.lastError && !state.kids.running && state.kids.state !== "paused") errors.push(`Возраст: ${state.kids.lastError}`);
  return errors;
}

function renderRebuildBanner() {
  const dirty = !!(state.status && state.status.outputDirty);
  $("rebuildOutput").classList.toggle("hidden", !dirty || jobActive() || !!state.localBusy);
}

function renderJob() {
  renderProcesses();
  renderRebuildBanner();
}

function renderProcesses() {
  const ring = $("processRing");
  const list = $("processList");
  if (!ring || !list) return;
  const jobs = processJobs();
  const notices = processNotices();
  const errors = processErrors();
  const measured = jobs.filter((job) => job.percent >= 0);
  const busy = jobs.length > 0;
  const visible = busy || notices.length > 0 || errors.length > 0;
  const percentEl = $("processPercent");
  ring.className = busy ? "radial-progress text-primary" : visible ? "radial-progress text-warning" : "radial-progress text-base-content/30";
  ring.replaceChildren();
  if (busy && measured.length) {
    const percent = Math.min(...measured.map((job) => job.percent));
    ring.style.setProperty("--value", String(percent));
    ring.setAttribute("aria-valuenow", String(percent));
    percentEl.textContent = `${percent}%`;
    percentEl.classList.remove("hidden");
  } else if (busy) {
    ring.style.setProperty("--value", "18");
    ring.removeAttribute("aria-valuenow");
    percentEl.textContent = "";
    percentEl.classList.add("hidden");
  } else {
    ring.style.setProperty("--value", visible ? "100" : "0");
    ring.setAttribute("aria-valuenow", visible ? "100" : "0");
    percentEl.textContent = "";
    percentEl.classList.add("hidden");
  }
  $("processButton").setAttribute("aria-label", busy ? `Процессы: ${jobs.length}` : visible ? "Процессы: есть пауза или ошибка" : "Процессы");
  $("processMenu").classList.toggle("hidden", !visible);
  if (!visible) $("processMenu").classList.remove("dropdown-open");
  if (!jobs.length && !notices.length && !errors.length) {
    list.innerHTML = `<p class="text-sm text-base-content/60">Сейчас ничего не выполняется.</p>`;
    return;
  }
  list.innerHTML = [
    ...jobs.map((job) => {
      const percent = job.percent >= 0 ? `<span class="shrink-0 text-xs tabular-nums text-primary">${job.percent}%</span>` : `<span class="loading loading-spinner loading-xs text-primary"></span>`;
      const bar = job.percent >= 0 ? `<progress class="progress progress-primary mt-1 h-1.5 w-full" max="100" value="${job.percent}"></progress>` : "";
      return `<div><div class="flex items-start justify-between gap-3"><strong class="text-sm">${escapeHtml(job.title)}</strong>${percent}</div><p class="mt-0.5 text-xs text-base-content/60">${escapeHtml(job.detail)}</p>${bar}</div>`;
    }),
    ...notices.map((text) => `<p class="text-xs text-warning">${escapeHtml(text)}</p>`),
    ...errors.map((text) => `<p class="text-xs text-warning">${escapeHtml(text)}</p>`),
  ].join("");
}

async function pollStatus() {
  try {
    const wasActive = jobActive();
    const data = await api("/api/status");
    state.status = data.status || {};
    if (data.stats) state.stats = data.stats;
    if (data.publicUrl) state.publicUrl = data.publicUrl;
    if (data.vod) state.vod = data.vod;
    renderTMDBStatus(state.vod && state.vod.tmdb);
    try {
      state.kids = await api("/api/kids");
    } catch {
      // Keep the last kids status if this poll fails.
    }
    renderStatus();
    renderJob();
    renderVOD();
    renderSources();
    renderOutput();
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

function wideEditor() {
  return window.matchMedia("(min-width: 1280px)").matches;
}

function desktopGroups() {
  return window.matchMedia("(min-width: 1024px)").matches;
}

function syncEditorLayout() {
  const open = !$("inspector").classList.contains("hidden");
  $("editor").className = open ? ui.editorOpen : ui.editorClosed;
  $("inspectorBackdrop").classList.toggle("hidden", !open || wideEditor());
  document.body.classList.toggle("overflow-hidden", open && !wideEditor() && viewName() === "channels");
}

function syncGroupPane() {
  const pane = $("groupPane");
  const mobileOpen = state.groupsOpen && !desktopGroups();
  pane.className = mobileOpen ? ui.groupPaneOpen : ui.groupPane + (desktopGroups() ? "" : " hidden");
  $("groupBackdrop").classList.toggle("hidden", !mobileOpen);
  const q = $("search").value.trim();
  const group = state.groups.find((g) => g.id === state.currentGroup);
  $("groupPickerLabel").textContent = q ? "Поиск" : (group ? group.name : "Группа");
}

function closeEditor() {
  $("inspector").classList.add("hidden");
  state.editing = null;
  renderChannels();
  syncEditorLayout();
}

function closeChannelMenus() {
  ["channelMenu"].forEach((id) => {
    const menu = $(id);
    if (menu) menu.open = false;
  });
}

let shownView = "";

function setView() {
  const view = viewName();
  $("viewChannels").classList.toggle("hidden", view !== "channels");
  $("viewSources").classList.toggle("hidden", view !== "sources");
  $("viewLibrary").classList.toggle("hidden", view !== "library");
  $("viewOutput").classList.toggle("hidden", view !== "output");
  $("pageHead").classList.add("hidden");
  if (view !== "channels") {
    state.groupsOpen = false;
    $("inspector").classList.add("hidden");
    state.editing = null;
  }
  document.querySelectorAll("nav a[data-view]").forEach((a) => {
    a.className = a.dataset.view === view ? ui.navActive : ui.nav;
  });
  if (shownView !== view) {
    shownView = view;
    document.querySelector(`nav a[data-view="${view}"]`)?.scrollIntoView({ inline: "nearest", block: "nearest" });
  }
  const titles = {
    channels: ["Каналы", "Группы и каналы перетаскиваются за ручку слева. Поиск ищет по всей библиотеке."],
    sources: ["Источники", "Добавьте один или несколько плейлистов и гидов. Ссылки хранятся только на сервере."],
    library: ["Видеотека", "КиноПаб — основной каталог. VPortal и Успех ТВ добавляют только то, чего в КиноПаб нет. В Lume используйте Xtream."],
    output: ["Выход для Lume", "Скопируйте ссылки и при необходимости сохраните резервную копию правок."],
  };
  $("pageTitle").textContent = titles[view][0];
  $("pageLead").textContent = titles[view][1];
}

function renderStatus() {
  renderProcesses();
}

function dragHandle(enabled) {
  const handle = document.createElement("button");
  handle.type = "button";
  handle.dataset.dragHandle = "1";
  handle.className = enabled ? ui.handle : ui.handleOff;
  handle.setAttribute("aria-label", "Перетащить");
  handle.dataset.tip = "Перетащить";
  handle.innerHTML = `<svg viewBox="0 0 16 16" class="h-4 w-4 fill-current" aria-hidden="true"><circle cx="5" cy="3.5" r="1.2"></circle><circle cx="11" cy="3.5" r="1.2"></circle><circle cx="5" cy="8" r="1.2"></circle><circle cx="11" cy="8" r="1.2"></circle><circle cx="5" cy="12.5" r="1.2"></circle><circle cx="11" cy="12.5" r="1.2"></circle></svg>`;
  handle.addEventListener("click", (ev) => ev.stopPropagation());
  return handle;
}

function overflowMenu(label, items) {
  const details = document.createElement("details");
  details.className = "dropdown dropdown-end shrink-0";
  details.addEventListener("click", (ev) => ev.stopPropagation());
  const summary = document.createElement("summary");
  summary.className = "btn btn-ghost btn-square text-base-content/60";
  summary.setAttribute("aria-label", label);
  summary.dataset.tip = label;
  summary.innerHTML = `<svg viewBox="0 0 16 16" class="h-4 w-4 fill-current" aria-hidden="true"><circle cx="3" cy="8" r="1.3"></circle><circle cx="8" cy="8" r="1.3"></circle><circle cx="13" cy="8" r="1.3"></circle></svg>`;
  summary.addEventListener("click", () => {
    requestAnimationFrame(() => {
      const parent = details.closest(".overflow-auto");
      if (!parent) return;
      const bound = parent.getBoundingClientRect();
      const rect = details.getBoundingClientRect();
      details.classList.toggle("dropdown-top", bound.bottom - rect.bottom < 148);
    });
  });
  const menu = document.createElement("div");
  menu.className = "dropdown-content z-20 mt-1 grid min-w-44 gap-1 rounded-box border border-base-300 bg-base-100 p-2 shadow-xl";
  items.forEach(([text, onClick, danger]) => {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "btn btn-ghost justify-start" + (danger ? " text-error" : "");
    button.textContent = text;
    button.addEventListener("click", (ev) => {
      ev.stopPropagation();
      details.open = false;
      onClick();
    });
    menu.append(button);
  });
  details.append(summary, menu);
  return details;
}

function renderGroups() {
  const list = $("groupList");
  list.innerHTML = "";
  state.groups.forEach((g) => {
    const li = document.createElement("li");
    li.className = g.id === state.currentGroup ? ui.groupActive : ui.group;
    li.dataset.groupId = g.id;
    const title = document.createElement("div");
    title.className = "min-w-0 flex-1";
    title.innerHTML = `<div class="truncate">${escapeHtml(g.name)}${g.hidden ? " · скрыта" : ""}</div>`;
    const count = document.createElement("span");
    count.className = "shrink-0 text-sm tabular-nums text-base-content/50";
    count.textContent = String(g.visible);
    const actions = [[g.hidden ? "Показать" : "Скрыть", () => groupAction({ action: "hide", id: g.id, hidden: !g.hidden })], ["Переименовать", () => {
      const name = prompt("Новое имя группы", g.name);
      if (name) groupAction({ action: "rename", id: g.id, name });
    }]];
    if (g.id !== "ungrouped") {
      actions.push(["Удалить", () => {
        if (confirm(`Удалить группу «${g.name}»? Каналы перейдут в «Без группы».`)) {
          groupAction({ action: "delete", id: g.id });
        }
      }, true]);
    }
    li.append(dragHandle(true), title, count, overflowMenu("Действия с группой", actions));
    li.addEventListener("click", (ev) => {
      if (ev.target.closest("button, summary, details") || state.dragging || state.ignoreClick) return;
      state.currentGroup = g.id;
      state.groupsOpen = false;
      $("search").value = "";
      render();
    });
    list.append(li);
  });
  bindSortable(list, "[data-group-id]", saveGroupOrder);
  fillGroupSelects();
  syncGroupPane();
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

function syncSelection() {
  const items = visibleChannels();
  const selectedVisible = items.filter((ch) => state.selected.has(ch.key)).length;
  const box = $("selectVisible");
  box.disabled = items.length === 0;
  box.checked = items.length > 0 && selectedVisible === items.length;
  box.indeterminate = selectedVisible > 0 && selectedVisible < items.length;
  $("selectedCount").textContent = `Выбрано ${state.selected.size}`;
  $("bulkbar").classList.toggle("hidden", state.selected.size === 0);
  $("channelList").querySelectorAll("[data-channel-key]").forEach((row) => {
    const check = row.querySelector("input[type=checkbox]");
    if (check) check.checked = state.selected.has(row.dataset.channelKey);
  });
}

function channelNote(ch) {
  if (!ch.available) return "нет у провайдера";
  if (!ch.tvgId) return "нет EPG";
  if (ch.hidden) return "скрыт";
  if (ch.isNew) return "новый";
  if (ch.epgMode === "manual") return "вручную";
  return "";
}

function renderChannels() {
  const group = state.groups.find((g) => g.id === state.currentGroup);
  const q = $("search").value.trim();
  $("groupTitle").textContent = q ? "Результаты поиска" : (group ? group.name : "Каналы");
  const items = visibleChannels();
  $("groupMeta").textContent = channelCountLabel(items.length);
  $("emptyChannels").classList.toggle("hidden", state.channels.length > 0);
  $("channelList").classList.toggle("hidden", state.channels.length === 0);
  const list = $("channelList");
  list.innerHTML = "";
  items.forEach((ch) => {
    const row = document.createElement("div");
    const active = state.editing && state.editing.key === ch.key;
    row.className = (active ? ui.channelActive : ui.channel) + (ch.hidden || !ch.available ? " opacity-55" : "");
    row.dataset.channelKey = ch.key;
    const check = document.createElement("input");
    check.type = "checkbox";
    check.className = "checkbox";
    check.checked = state.selected.has(ch.key);
    check.addEventListener("click", (ev) => ev.stopPropagation());
    check.addEventListener("change", () => {
      if (check.checked) state.selected.add(ch.key);
      else state.selected.delete(ch.key);
      syncSelection();
    });
    const logo = document.createElement("img");
    logo.alt = "";
    logo.className = "h-10 w-10 rounded-lg bg-base-200 object-contain";
    logo.src = appUrl("logo/" + encodeURIComponent(ch.key));
    logo.addEventListener("error", () => {
      const fallback = document.createElement("div");
      fallback.className = "grid h-10 w-10 place-items-center rounded-lg bg-base-200 text-xs text-base-content/60";
      fallback.textContent = (ch.name || "?").slice(0, 1);
      logo.replaceWith(fallback);
    });
    const info = document.createElement("div");
    info.className = "min-w-0";
    const note = channelNote(ch);
    const meta = q ? groupName(ch.groupId) : "";
    info.innerHTML = `<div class="truncate">${escapeHtml(ch.name)}</div>${meta || note ? `<div class="truncate text-sm ${note && !ch.available || note === "нет EPG" ? "text-warning" : "text-base-content/60"}">${escapeHtml([meta, note].filter(Boolean).join(" · "))}</div>` : ""}`;
    const number = document.createElement("span");
    number.className = "w-8 text-right text-sm tabular-nums text-base-content/50";
    number.textContent = ch.number ? String(ch.number) : "";
    row.append(
      dragHandle(!q),
      check,
      logo,
      info,
      number,
      overflowMenu("Действия с каналом", [
        [ch.hidden ? "Показать" : "Скрыть", () => saveChannel({ key: ch.key, hidden: !ch.hidden })],
        ["Править", () => openEditor(ch)],
      ]),
    );
    row.addEventListener("click", (ev) => {
      if (ev.target.closest("button, input, summary, details") || state.dragging || state.ignoreClick) return;
      openEditor(ch);
    });
    list.append(row);
  });
  syncSelection();
  syncGroupPane();
  if (!q) bindSortable(list, "[data-channel-key]", saveChannelOrder);
}

function sourceCountLabel(count, one, few, many) {
  const n = Math.abs(count) % 100;
  const n1 = n % 10;
  const word = n > 10 && n < 20 ? many : n1 === 1 ? one : n1 >= 2 && n1 <= 4 ? few : many;
  return `${count} ${word}`;
}

function renderSources() {
  const playlists = state.sources.playlists || [];
  const epgs = state.sources.epgs || [];
  if ($("sourcesSummary")) {
    $("sourcesSummary").textContent = `${sourceCountLabel(playlists.length, "плейлист", "плейлиста", "плейлистов")} · ${sourceCountLabel(epgs.length, "гид", "гида", "гидов")}`;
  }
  renderSourceList("playlistList", playlists, "playlist");
  renderSourceList("epgList", epgs, "epg");
}

function setSourceFormVisible(kind, visible) {
  const form = $(kind === "epg" ? "epgForm" : "playlistForm");
  form.classList.toggle("hidden", !visible);
  form.classList.toggle("grid", !!visible);
}

function renderSourceList(id, items, kind) {
  const root = $(id);
  root.innerHTML = "";
  if (!items.length) {
    root.innerHTML = `<p class="py-2 text-sm text-base-content/60">Пока ничего не добавлено.</p>`;
    const form = $(kind === "epg" ? "epgForm" : "playlistForm");
    if (form.classList.contains("hidden")) setSourceFormVisible(kind, true);
    return;
  }
  items.forEach((src) => {
    const row = document.createElement("div");
    row.className = "flex items-center gap-3 border-t border-base-300 py-3 first:border-t-0 first:pt-0";
    const text = document.createElement("div");
    text.className = "min-w-0 flex-1";
    text.innerHTML = `
      <strong class="block truncate">${escapeHtml(src.name)}</strong>
      <p class="truncate text-sm ${src.lastError ? "text-error" : "text-base-content/60"}">${escapeHtml(src.maskedUrl || "")}</p>
      <p class="text-sm ${src.lastError ? "text-error" : "text-base-content/60"}">${escapeHtml(src.lastError ? "Ошибка: " + src.lastError : (src.enabled ? "Обновлён: " + fmt(src.lastOk) : "Выключен"))}</p>
      ${src.enabled ? `<p class="text-sm text-base-content/60">Следующее: ${escapeHtml(fmt(kind === "epg" ? (state.status || {}).epgNext : (state.status || {}).playlistNext))}</p>` : ""}
    `;
    const toggle = document.createElement("input");
    toggle.type = "checkbox";
    toggle.className = "toggle toggle-primary";
    toggle.checked = !!src.enabled;
    toggle.setAttribute("aria-label", src.enabled ? "Выключить" : "Включить");
    toggle.addEventListener("change", () => updateSource({ kind, id: src.id, enabled: toggle.checked }));
    row.append(text, toggle, overflowMenu("Действия с источником", [
      ["Переименовать", () => {
        const name = prompt("Новое название", src.name);
        if (name) updateSource({ kind, id: src.id, name });
      }],
      ["Заменить URL", () => {
        const url = prompt("Новый URL");
        if (url) updateSource({ kind, id: src.id, url });
      }],
      ["Удалить", () => {
        if (confirm(`Удалить «${src.name}»?`)) deleteSource(kind, src.id);
      }, true],
    ]));
    root.append(row);
  });
}

function outputStatsText(movies, series, channels) {
  return `${sourceCountLabel(movies || 0, "фильм", "фильма", "фильмов")} · ${sourceCountLabel(series || 0, "сериал", "сериала", "сериалов")} · ${sourceCountLabel(channels || 0, "канал", "канала", "каналов")}`;
}

function renderOutput() {
  const st = state.stats || {};
  const vod = state.vod || {};
  const channels = st.visible || 0;
  if ($("outputSummary")) {
    $("outputSummary").textContent = `${channels} каналов в Lume · ${st.unmatched || 0} без EPG · скрыто ${st.hidden || 0}`;
  }
  if ($("playlistStats")) $("playlistStats").textContent = outputStatsText(0, 0, channels);
  if ($("xtreamStats")) $("xtreamStats").textContent = outputStatsText(vod.xtreamMovies ?? vod.movies, vod.xtreamSeries ?? vod.series, channels);
  if ($("xtreamHideAnime") && document.activeElement !== $("xtreamHideAnime")) {
    $("xtreamHideAnime").checked = !!vod.hideAnime;
  }
  if ($("kidsStats")) $("kidsStats").textContent = outputStatsText(vod.kidsMovies, vod.kidsSeries, vod.kidsChannels);
  if ($("kidsHideAnime") && document.activeElement !== $("kidsHideAnime")) {
    $("kidsHideAnime").checked = !!vod.kidsHideAnime;
  }
  const base = lumeBase();
  $("m3uUrl").value = base ? base + "/playlist.m3u" : "Укажите public_url";
  $("epgUrl").value = base ? base + "/epg.xml.gz" : "Укажите public_url";
  $("publicUrlHint").classList.toggle("hidden", !!base);
  $("xtreamUrl").value = base || "Укажите public_url";
  $("xtreamUser").value = vod.xtreamUsername || "portal";
  $("xtreamPass").value = vod.xtreamPassword || "";
  const kidsOn = !!vod.kidsEnabled;
  if ($("kidsOutputHint")) {
    $("kidsOutputHint").textContent = kidsOn
      ? "Отдельный вход: детские каналы и фильмы подходящего возраста."
      : "Детский режим выключен в видеотеке.";
  }
  if ($("kidsOutputFields")) {
    $("kidsOutputFields").classList.toggle("hidden", !kidsOn);
  }
  if ($("kidsUrl")) $("kidsUrl").value = base || "Укажите public_url";
  if ($("kidsUser")) $("kidsUser").value = vod.kidsUsername || "kids";
  if ($("kidsPass")) $("kidsPass").value = kidsOn ? (vod.kidsPassword || "") : "";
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
  syncGroupPane();
  scrollSettingsHash();
}

let scrolledSettingsHash = "";

function scrollSettingsHash() {
  const id = location.hash.slice(1);
  if (!id.startsWith("settings") || viewName() !== "library") {
    scrolledSettingsHash = "";
    return;
  }
  if (scrolledSettingsHash === location.href) return;
  const target = document.getElementById(id);
  if (!target) return;
  scrolledSettingsHash = location.href;
  target.scrollIntoView({ block: "start" });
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
  state.groupsOpen = false;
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
    li.className = "cursor-pointer rounded-field px-3 py-2 text-sm text-base-content/80 hover:bg-base-300";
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
    li.className = "cursor-pointer border-b border-base-300 py-2 text-sm hover:text-primary";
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
$("selectVisible").addEventListener("change", () => {
  visibleChannels().forEach((ch) => {
    if ($("selectVisible").checked) state.selected.add(ch.key);
    else state.selected.delete(ch.key);
  });
  syncSelection();
});
$("groupPicker").addEventListener("click", (ev) => {
  ev.stopPropagation();
  state.groupsOpen = !state.groupsOpen;
  syncGroupPane();
});
$("groupBackdrop").addEventListener("click", () => {
  state.groupsOpen = false;
  syncGroupPane();
});
$("addGroup").addEventListener("click", async () => {
  const name = prompt("Имя новой группы");
  if (name) applyLibrary(await api("/api/groups", { method: "POST", body: JSON.stringify({ action: "create", name }) }));
});
$("selectGroup").addEventListener("click", () => {
  state.channels.filter((ch) => ch.groupId === state.currentGroup).forEach((ch) => state.selected.add(ch.key));
  syncSelection();
});
$("selectSearch").addEventListener("click", () => {
  visibleChannels().forEach((ch) => state.selected.add(ch.key));
  syncSelection();
});
$("clearSelect").addEventListener("click", () => {
  state.selected.clear();
  syncSelection();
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
  closeChannelMenus();
  const data = await api("/api/match", { method: "POST", body: JSON.stringify({ mode: "unmatched" }) });
  applyLibrary(data);
  showMatch(data);
});
$("matchAuto").addEventListener("click", async () => {
  closeChannelMenus();
  const data = await api("/api/match", { method: "POST", body: JSON.stringify({ mode: "auto" }) });
  applyLibrary(data);
  showMatch(data);
});
$("autoNumber").addEventListener("click", async () => {
  closeChannelMenus();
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
  closeEditor();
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
$("closeInspector").addEventListener("click", closeEditor);
$("inspectorBackdrop").addEventListener("click", closeEditor);
document.addEventListener("keydown", (ev) => {
  if (ev.key !== "Escape" || $("matchDialog").open) return;
  const openMenu = document.querySelector("details.dropdown[open]");
  if (openMenu) {
    openMenu.open = false;
    return;
  }
  if (state.groupsOpen) {
    state.groupsOpen = false;
    syncGroupPane();
    return;
  }
  if (!$("inspector").classList.contains("hidden")) closeEditor();
});
window.addEventListener("resize", () => {
  if (desktopGroups()) state.groupsOpen = false;
  syncGroupPane();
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
    setSourceFormVisible(kind, false);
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
$("playlistAddBtn").addEventListener("click", () => {
  setSourceFormVisible("playlist", true);
  $("playlistForm").querySelector("input")?.focus();
});
$("epgAddBtn").addEventListener("click", () => {
  setSourceFormVisible("epg", true);
  $("epgForm").querySelector("input")?.focus();
});
$("playlistAddCancel").addEventListener("click", () => setSourceFormVisible("playlist", false));
$("epgAddCancel").addEventListener("click", () => setSourceFormVisible("epg", false));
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
$("processButton").addEventListener("click", (ev) => {
  ev.stopPropagation();
  $("processMenu").classList.toggle("dropdown-open");
});
document.addEventListener("click", (ev) => {
  document.querySelectorAll("details.dropdown[open]").forEach((menu) => {
    if (!menu.contains(ev.target)) menu.open = false;
  });
  if (!$("processMenu").contains(ev.target)) $("processMenu").classList.remove("dropdown-open");
});
window.addEventListener("popstate", render);
window.addEventListener("hashchange", () => {
  scrolledSettingsHash = "";
  scrollSettingsHash();
});

function vodCountText(item) {
  if (!item) return "";
  if (item.error) return item.error;
  if (item.updating) return "обновляется";
  return `${item.movies || 0} фильмов · ${item.series || 0} сериалов`;
}

function renderVOD() {
  const vod = state.vod || {};
  const summary = $("vodSummary");
  if (summary) {
    summary.textContent = vod.updating
      ? "Каталог обновляется…"
      : `${vod.xtreamMovies ?? vod.movies ?? 0} фильмов · ${vod.xtreamSeries ?? vod.series ?? 0} сериалов`;
  }
  const u = vod.uspeh;
  const status = $("uspehState");
  if (status) {
    status.className = u?.error ? "text-sm text-error" : "text-sm text-base-content/60";
    status.textContent = vod.uspehEnabled === false ? "Отключён."
      : !u ? "Появится в Xtream после синхронизации."
      : vodCountText(u);
  }
  const kp = vod.kinopub;
  const kinoStatus = $("kinopubState");
  if (kinoStatus) {
    kinoStatus.className = kp?.error ? "text-sm text-error" : "text-sm text-base-content/60";
    kinoStatus.textContent = vod.kinopubEnabled === false ? "Отключён."
      : !kp ? "Появится в Xtream после синхронизации."
      : vodCountText(kp);
  }
  if ($("uspehEnabled")?.checked && u && !u.error) $("uspehSwitchState").textContent = vodCountText(u);
  if ($("kinopubEnabled")?.checked && kp && !kp.error) $("kinopubSwitchState").textContent = vodCountText(kp);
  renderSourceTimes("portalTimes", !!$("portalEnabled")?.checked, vod.updatedAt, vod.nextAt);
  renderSourceTimes("uspehTimes", !!$("uspehEnabled")?.checked, u?.updatedAt, u?.nextAt);
  renderSourceTimes("kinopubTimes", !!$("kinopubEnabled")?.checked, kp?.updatedAt, kp?.nextAt);
}

function renderSourceTimes(id, visible, updatedAt, nextAt) {
  const node = $(id);
  if (!node) return;
  node.classList.toggle("hidden", !visible);
  if (!visible) {
    node.textContent = "";
    return;
  }
  node.textContent = `Обновлён: ${fmt(updatedAt)} · Следующее: ${fmt(nextAt)}`;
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

function setClearRow(id, on) {
  const row = $(id);
  if (!row) return;
  row.classList.toggle("hidden", !on);
  row.classList.toggle("flex", !!on);
}

function setKidsFieldsVisible(visible) {
  const fields = $("kidsFields");
  fields.classList.toggle("hidden", !visible);
  fields.classList.toggle("grid", !!visible);
}

function kidsForeignRatings() {
  return [...document.querySelectorAll("[data-kids-rating]")]
    .filter((input) => input.checked)
    .map((input) => input.dataset.kidsRating);
}

function setKidsForeignRatings(list) {
  const selected = new Set(Array.isArray(list) ? list : []);
  document.querySelectorAll("[data-kids-rating]").forEach((input) => {
    input.checked = selected.has(input.dataset.kidsRating);
  });
}

const refreshHourChoices = [1, 3, 6, 9, 12, 24];

function fillRefreshSelect(id, value, fallback) {
  const select = $(id);
  if (!select) return;
  const hours = Number(value) || fallback;
  const choices = refreshHourChoices.includes(hours) ? refreshHourChoices : [...refreshHourChoices, hours].sort((a, b) => a - b);
  select.innerHTML = choices.map((item) => `<option value="${item}">${item}</option>`).join("");
  select.value = String(hours);
}

function applyRefreshSettings(data) {
  fillRefreshSelect("playlistRefreshHours", data.playlistRefreshHours, 6);
  fillRefreshSelect("epgRefreshHours", data.epgRefreshHours, 12);
  fillRefreshSelect("catalogRefreshHours", data.catalogRefreshHours, 12);
  fillRefreshSelect("kinoFreshHours", data.kinoFreshHours, 12);
  rememberRefreshBaseline();
}

function refreshSnapshot() {
  return JSON.stringify({
    playlistRefreshHours: Number($("playlistRefreshHours")?.value || 0),
    epgRefreshHours: Number($("epgRefreshHours")?.value || 0),
    catalogRefreshHours: Number($("catalogRefreshHours")?.value || 0),
    kinoFreshHours: Number($("kinoFreshHours")?.value || 0),
  });
}

let refreshBaseline = "";

function rememberRefreshBaseline() {
  refreshBaseline = refreshSnapshot();
  syncRefreshSave();
}

function syncRefreshSave() {
  const button = $("refreshSave");
  if (!button) return;
  const dirty = !!refreshBaseline && refreshSnapshot() !== refreshBaseline;
  button.classList.toggle("hidden", !dirty);
}

let kinopoiskSavedCount = 0;
let kinopoiskRemove = new Set();

function renderKinopoiskKeys() {
  const list = $("kinopoiskKeyList");
  if (!list) return;
  list.replaceChildren();
  const clearAll = $("clearKinopoisk") && $("clearKinopoisk").checked;
  for (let i = 0; i < kinopoiskSavedCount; i++) {
    const removed = clearAll || kinopoiskRemove.has(i);
    const row = document.createElement("div");
    row.className = "flex items-center justify-between gap-2 text-sm";
    const label = document.createElement("span");
    label.className = removed ? "text-base-content/50" : "text-base-content/80";
    label.textContent = removed ? `Ключ ${i + 1} будет удалён` : `Ключ ${i + 1} сохранён`;
    const button = document.createElement("button");
    button.type = "button";
    button.className = "btn btn-ghost btn-xs border border-base-300";
    button.textContent = removed && !clearAll ? "Отменить" : "Удалить";
    button.disabled = !!clearAll;
    button.addEventListener("click", () => {
      if (kinopoiskRemove.has(i)) kinopoiskRemove.delete(i);
      else kinopoiskRemove.add(i);
      renderKinopoiskKeys();
      syncSettingsSave();
    });
    row.append(label, button);
    list.append(row);
  }
}

function applySettingsView(data) {
  applyRefreshSettings(data);
  $("publicUrl").value = data.publicUrl || "";
  $("xtreamUsername").value = data.xtreamUsername || "";
  $("xtreamPassword").placeholder = data.xtreamSet ? "пароль сохранён" : "пароль Xtream";
  $("kidsEnabled").checked = !!data.kidsEnabled;
  $("kidsSwitchState").textContent = data.kidsEnabled ? "Включён" : "Выключен";
  setKidsFieldsVisible(!!data.kidsEnabled);
  $("kidsUsername").value = data.kidsUsername || "kids";
  $("kidsPassword").placeholder = data.kidsPasswordSet ? "отдельный пароль сохранён" : "как основной";
  $("kidsMaxAge").value = String(data.kidsMaxAge ?? 12);
  setKidsForeignRatings(data.kidsForeignRatings);
  $("kidsTvGroups").value = (data.kidsTvGroups || []).join(", ");
  loadKidsStatus();
  renderSourceSwitch("portal", data.portalConfigured, data.portalEnabled);
  renderSourceSwitch("uspeh", data.uspehSet, data.uspehEnabled);
  renderSourceSwitch("kinopub", data.kinopubSet, data.kinopubEnabled);
  $("portalState").textContent = data.portalConfigured ? "Ссылка сохранена." : "Ссылка ещё не задана.";
  $("uspehUrl").value = data.uspehUrl || "";
  $("uspehToken").placeholder = data.uspehSet ? "токен сохранён" : "токен из личного кабинета";
  setClearRow("clearUspehRow", data.uspehSet);
  $("kinopubUrl").value = data.kinopubUrl || "";
  $("kinopubClientId").placeholder = data.kinopubClientSet ? "сохранён" : "client_id";
  $("kinopubClientSecret").placeholder = data.kinopubClientSet ? "сохранён" : "client_secret";
  setClearRow("clearKinopubRow", data.kinopubClientSet || data.kinopubSet);
  $("kinopubConnect").disabled = !data.kinopubUrl || !data.kinopubClientSet;
  $("kinopubRefresh").disabled = !data.kinopubSet || !data.kinopubEnabled;
  $("kinopubAutoFresh").checked = !!data.kinopubAutoFresh;
  $("kinopubAuth").textContent = data.kinopubSet ? "Подключён." : data.kinopubClientSet ? "Ключи сохранены. Получите код и подтвердите устройство." : "Ещё не подключён.";
  $("tmdbApiKey").placeholder = data.tmdbSet ? "ключ сохранён" : "ключ не задан";
  $("imdbApiKey").placeholder = data.imdbSet ? "ключ сохранён" : "ключ не задан";
  kinopoiskSavedCount = Number(data.kinopoiskCount || (data.kinopoiskSet ? 1 : 0));
  kinopoiskRemove = new Set();
  $("kinopoiskApiKey").placeholder = kinopoiskSavedCount ? "добавить ещё ключ" : "ключ не задан";
  renderKinopoiskKeys();
  setClearRow("clearTmdbRow", data.tmdbSet);
  setClearRow("clearImdbRow", data.imdbSet);
  setClearRow("clearKinopoiskRow", data.kinopoiskSet);
  renderVOD();
  rememberSettingsBaseline();
}

let settingsBaseline = "";

function settingsSnapshot() {
  return JSON.stringify({
    publicUrl: $("publicUrl").value.trim(),
    xtreamUsername: $("xtreamUsername").value.trim(),
    xtreamPassword: $("xtreamPassword").value.trim(),
    kidsEnabled: $("kidsEnabled").checked,
    kidsUsername: $("kidsUsername").value.trim(),
    kidsPassword: $("kidsPassword").value.trim(),
    kidsMaxAge: Number($("kidsMaxAge").value),
    kidsForeignRatings: kidsForeignRatings().join(","),
    kidsTvGroups: $("kidsTvGroups").value.split(",").map((s) => s.trim()).filter(Boolean).join(", "),
    portalLink: $("portalLink").value.trim(),
    uspehUrl: $("uspehUrl").value.trim(),
    uspehToken: $("uspehToken").value.trim(),
    clearUspeh: $("clearUspeh").checked,
    kinopubUrl: $("kinopubUrl").value.trim(),
    kinopubClientId: $("kinopubClientId").value.trim(),
    kinopubClientSecret: $("kinopubClientSecret").value.trim(),
    kinopubAutoFresh: $("kinopubAutoFresh").checked,
    clearKinopub: $("clearKinopub").checked,
    tmdbApiKey: $("tmdbApiKey").value.trim(),
    imdbApiKey: $("imdbApiKey").value.trim(),
    kinopoiskApiKey: $("kinopoiskApiKey").value.trim(),
    removeKinopoiskKeys: [...kinopoiskRemove].sort((a, b) => a - b).join(","),
    clearTmdb: $("clearTmdb").checked,
    clearImdb: $("clearImdb").checked,
    clearKinopoisk: $("clearKinopoisk").checked,
  });
}

function settingsDirty() {
  return !!settingsBaseline && settingsSnapshot() !== settingsBaseline;
}

function syncSettingsSave() {
  const bar = $("settingsSaveBar");
  const errorVisible = !$("settingsError").classList.contains("hidden");
  const show = settingsDirty() || errorVisible;
  bar.classList.toggle("hidden", !show);
  bar.classList.toggle("flex", show);
}

function rememberSettingsBaseline() {
  settingsBaseline = settingsSnapshot();
  $("settingsOk").classList.add("hidden");
  syncSettingsSave();
}

function showSettingsError(message) {
  $("settingsError").textContent = message || "";
  $("settingsError").classList.toggle("hidden", !message);
  $("settingsOk").classList.add("hidden");
  syncSettingsSave();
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

function renderTMDBStatus(st) {
  if (!$("tmdbMatchStatus")) return;
  if (!st) {
    $("tmdbMatchStatus").textContent = "Сопоставление TMDB ещё не запускалось.";
    return;
  }
  const parts = [];
  if (st.needKey) parts.push("Нужен ключ TMDB");
  if (st.running) {
    const total = st.total || 0;
    const done = st.done || 0;
    parts.push(total > 0 ? `проход ${done} / ${total}` : "идёт сопоставление");
  }
  parts.push(`найдено: ${st.matched || 0}`);
  parts.push(`без id: ${st.missed || 0}`);
  if (st.paused) parts.push("пауза по лимиту");
  if (st.lastError && !st.needKey) parts.push(st.lastError);
  $("tmdbMatchStatus").textContent = parts.join(" · ");
}

function renderKidsStatus(st) {
  if (!st) return;
  state.kids = st;
  renderProcesses();
  if (!$("kidsScanStatus")) return;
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
  parts.push(`российских: ${st.russian || 0}`);
  if (st.temporary) parts.push(`временных: ${st.temporary}`);
  if (st.waitingRussian) parts.push(`ждут российский рейтинг: ${st.waitingRussian}`);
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
  setKidsFieldsVisible($("kidsEnabled").checked);
});

$("kidsScanBtn").addEventListener("click", async () => {
  try {
    renderKidsStatus(await api("/api/kids", { method: "POST" }));
    toast("Проверка возрастных рейтингов запущена.");
  } catch (err) {
    toast(err.message || "Не удалось запустить проверку.");
  }
});

["playlistRefreshHours", "epgRefreshHours", "catalogRefreshHours", "kinoFreshHours"].forEach((id) => {
  $(id)?.addEventListener("change", syncRefreshSave);
});
$("refreshSave")?.addEventListener("click", async () => {
  const hours = {
    playlistRefreshHours: Number($("playlistRefreshHours").value),
    epgRefreshHours: Number($("epgRefreshHours").value),
    catalogRefreshHours: Number($("catalogRefreshHours").value),
    kinoFreshHours: Number($("kinoFreshHours").value),
  };
  if ([hours.playlistRefreshHours, hours.epgRefreshHours, hours.catalogRefreshHours, hours.kinoFreshHours].some((value) => !refreshHourChoices.includes(value))) {
    toast("Выберите интервал из списка.");
    return;
  }
  try {
    applyRefreshSettings(await api("/api/settings", { method: "POST", body: JSON.stringify(hours) }));
    toast("Время обновления сохранено.");
  } catch (err) {
    toast(err.message || "Не удалось сохранить время обновления.");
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
        kidsForeignRatings: kidsForeignRatings(),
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
        removeKinopoiskKeys: [...kinopoiskRemove].sort((a, b) => a - b),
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
    kinopoiskRemove = new Set();
    $("clearTmdb").checked = false;
    $("clearImdb").checked = false;
    $("clearKinopoisk").checked = false;
    applySettingsView(data);
    pollStatus();
    toast("Настройки сохранены.");
  } catch (err) {
    showSettingsError(err.message || "Не удалось сохранить настройки.");
  }
});

$("settingsForm").addEventListener("input", syncSettingsSave);
$("settingsForm").addEventListener("change", () => {
  renderKinopoiskKeys();
  syncSettingsSave();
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
      $(id).className = result.ok ? "text-sm text-success" : "text-sm text-error";
      $(id).classList.remove("hidden");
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
      auth.className = "text-sm text-success";
      auth.textContent = "КиноПаб подключён.";
      kinopubPoll = 0;
      await loadSettings();
      pollStatus();
      return;
    }
    if (data.pending && data.userCode) {
      auth.className = "text-sm text-primary";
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
      auth.className = "text-sm text-error";
      auth.textContent = data.error;
    }
  } catch (err) {
    $("kinopubAuth").className = "text-sm text-error";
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

let iconTipTimer = 0;
let iconTipTarget = null;

function hideIconTip() {
  clearTimeout(iconTipTimer);
  iconTipTarget = null;
  $("iconTip").classList.add("hidden");
}

function placeIconTip(target) {
  const tip = $("iconTip");
  const rect = target.getBoundingClientRect();
  const width = tip.offsetWidth;
  const height = tip.offsetHeight;
  let left = rect.left + rect.width / 2 - width / 2;
  left = Math.max(8, Math.min(left, window.innerWidth - width - 8));
  let top = rect.top - height - 8;
  if (top < 8) top = rect.bottom + 8;
  tip.style.left = `${Math.round(left)}px`;
  tip.style.top = `${Math.round(top)}px`;
}

function showIconTip(target, immediate) {
  const text = target.getAttribute("data-tip");
  if (!text) return;
  clearTimeout(iconTipTimer);
  iconTipTarget = target;
  const reveal = () => {
    if (iconTipTarget !== target || !target.isConnected) return;
    const tip = $("iconTip");
    tip.textContent = text;
    tip.classList.remove("hidden");
    placeIconTip(target);
  };
  if (immediate) reveal();
  else iconTipTimer = setTimeout(reveal, 180);
}

function iconTipFrom(node) {
  return node && node.closest ? node.closest("[data-tip]") : null;
}

document.addEventListener("pointerover", (ev) => {
  const target = iconTipFrom(ev.target);
  if (target) showIconTip(target, false);
});
document.addEventListener("pointerout", (ev) => {
  const target = iconTipFrom(ev.target);
  if (!target) return;
  if (ev.relatedTarget && target.contains(ev.relatedTarget)) return;
  if (iconTipTarget === target) hideIconTip();
});
document.addEventListener("focusin", (ev) => {
  const target = iconTipFrom(ev.target);
  if (target) showIconTip(target, true);
});
document.addEventListener("focusout", (ev) => {
  const target = iconTipFrom(ev.target);
  if (target && iconTipTarget === target) hideIconTip();
});
document.addEventListener("scroll", hideIconTip, true);
document.addEventListener("pointerdown", hideIconTip);

$("kidsHideAnime").addEventListener("change", async () => {
  const box = $("kidsHideAnime");
  const hide = box.checked;
  busy(true, "Обновляю плейлист Xtream Kids…");
  try {
    await api("/api/settings", { method: "POST", body: JSON.stringify({ hideAnimeKids: hide }) });
    state.vod = { ...(state.vod || {}), kidsHideAnime: hide };
    await load();
    toast(hide ? "Аниме скрыто в детских фильмах и сериалах" : "Аниме снова в детских фильмах и сериалах");
  } catch (err) {
    box.checked = !hide;
    toast(err.message);
  } finally {
    busy(false);
  }
});

$("xtreamHideAnime").addEventListener("change", async () => {
  const box = $("xtreamHideAnime");
  const hide = box.checked;
  busy(true, "Обновляю плейлист Xtream…");
  try {
    await api("/api/settings", { method: "POST", body: JSON.stringify({ hideAnime: hide }) });
    state.vod = { ...(state.vod || {}), hideAnime: hide };
    await load();
    toast(hide ? "Аниме скрыто в фильмах и сериалах" : "Аниме снова в фильмах и сериалах");
  } catch (err) {
    box.checked = !hide;
    toast(err.message);
  } finally {
    busy(false);
  }
});

load().catch((err) => {
  toast(err.message);
}).finally(() => {
  pollStatus();
  loadSettings().catch(() => showSettingsError("Не удалось загрузить настройки."));
});
