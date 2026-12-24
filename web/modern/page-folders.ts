import { CyberdeckClient } from "../runtime/client";
import { DeckDef, PageDef, PageFolder } from "../runtime/types";
import { createIcon } from "./icons";
import { AppStore, projectDeckForProfile } from "./store";
import { showToast } from "./ui";

const TAB_DRAG_MIME = "application/x-cyberdeck-tab";

export interface PageTabsDeps {
  onSelectPage(pageId: string, focusTab: boolean): void;
  onDeckReordered(): void;
  onResetArmUI(): void;
}

let openFolderId = "";
let outsideListenerBound = false;

function hasFolderContainsPage(
  folderId: string,
  activePageId: string,
  folders: PageFolder[],
  pages: PageDef[]
): boolean {
  const childFolderIds = new Set<string>([folderId]);
  let changed = true;
  let guard = 0;
  while (changed && guard < folders.length + 2) {
    changed = false;
    guard++;
    for (const f of folders) {
      if (f.parentId && childFolderIds.has(f.parentId) && !childFolderIds.has(f.id)) {
        childFolderIds.add(f.id);
        changed = true;
      }
    }
  }
  return pages.some((p) => p.id === activePageId && p.folderId && childFolderIds.has(p.folderId));
}

function sortOrderValue(order: number | undefined, fallbackIdx: number): number {
  return typeof order === "number" && isFinite(order) && order !== 0 ? order : fallbackIdx + 1;
}

function persistReorderedDeckIfArmed(
  store: AppStore,
  client: CyberdeckClient,
  deps: PageTabsDeps
): void {
  const cd = store.state.canonicalDeck;
  if (!cd) return;
  if (!store.state.armToken) {
    if (store.state.editMode) {
      showToast("Tab order updated in editor draft (ARM + SAVE DECK to persist)", "info", {
        skipNotify: true,
      });
    } else {
      showToast("Tab order updated locally (ARM ops:admin to save to host)", "info", {
        skipNotify: true,
      });
    }
    return;
  }
  const armTok = store.state.armToken;
  client.requestJSON(
    "PUT",
    "/api/v1/deck",
    cd,
    (err, st, saved) => {
      deps.onResetArmUI();
      if (err) {
        if (st !== 403) {
          showToast("Save tab order failed: " + err.message, "error");
        }
        return;
      }
      if (saved) {
        store.state.canonicalDeck = saved as DeckDef;
        store.state.deck = projectDeckForProfile(store.state.canonicalDeck, store.state.currentProfile);
        deps.onDeckReordered();
      }
      showToast("Tab order saved to host", "ok");
    },
    { "X-Cyberdeck-Arm-Token": armTok }
  );
}

export function reorderDeckPages(
  store: AppStore,
  client: CyberdeckClient,
  sourcePageId: string,
  targetPageId: string,
  deps: PageTabsDeps
): boolean {
  if (!sourcePageId || !targetPageId || sourcePageId === targetPageId) return false;
  const cd = store.state.canonicalDeck;
  if (!cd || !Array.isArray(cd.pages)) return false;
  const fromIdx = cd.pages.findIndex((p) => p.id === sourcePageId);
  const toIdx = cd.pages.findIndex((p) => p.id === targetPageId);
  if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return false;

  const nextPages = cd.pages.slice();
  const [moved] = nextPages.splice(fromIdx, 1);
  nextPages.splice(toIdx, 0, moved);
  for (let i = 0; i < nextPages.length; i++) {
    nextPages[i].order = i + 1;
  }
  cd.pages = nextPages;
  store.state.deck = projectDeckForProfile(cd, store.state.currentProfile);
  deps.onDeckReordered();
  persistReorderedDeckIfArmed(store, client, deps);
  return true;
}

export function movePageByDelta(
  store: AppStore,
  client: CyberdeckClient,
  pageId: string,
  delta: -1 | 1,
  deps: PageTabsDeps
): boolean {
  const cd = store.state.canonicalDeck;
  if (!cd || !Array.isArray(cd.pages) || cd.pages.length < 2) return false;
  const idx = cd.pages.findIndex((p) => p.id === pageId);
  if (idx < 0) return false;
  const nextIdx = idx + delta;
  if (nextIdx < 0 || nextIdx >= cd.pages.length) return false;
  const targetId = cd.pages[nextIdx].id;
  return reorderDeckPages(store, client, pageId, targetId, deps);
}

function makePageTabButton(
  p: PageDef,
  globalIdx: number,
  activePageId: string,
  store: AppStore,
  client: CyberdeckClient,
  deps: PageTabsDeps
): HTMLButtonElement {
  const b = document.createElement("button");
  b.type = "button";
  b.id = "tab-" + p.id;
  b.dataset.pageId = p.id;
  b.dataset.idx = String(globalIdx);
  b.setAttribute("role", "tab");
  const isActive = p.id === activePageId;
  b.setAttribute("aria-selected", isActive ? "true" : "false");
  b.setAttribute("tabindex", isActive ? "0" : "-1");
  b.className = "btn tab-btn" + (isActive ? " active" : "");
  b.textContent = p.title;
  b.draggable = true;

  b.addEventListener("dragstart", (ev) => {
    if (!ev.dataTransfer) return;
    ev.dataTransfer.effectAllowed = "move";
    ev.dataTransfer.setData(TAB_DRAG_MIME, p.id);
    ev.dataTransfer.setData("text/plain", p.id);
    b.classList.add("is-dragging");
  });
  b.addEventListener("dragend", () => {
    b.classList.remove("is-dragging");
  });
  b.addEventListener("dragover", (ev) => {
    if (!ev.dataTransfer) return;
    const hasTab = Array.prototype.indexOf.call(ev.dataTransfer.types, TAB_DRAG_MIME) >= 0;
    if (!hasTab) return;
    ev.preventDefault();
    ev.dataTransfer.dropEffect = "move";
    b.classList.add("is-drag-over");
  });
  b.addEventListener("dragleave", () => {
    b.classList.remove("is-drag-over");
  });
  b.addEventListener("drop", (ev) => {
    b.classList.remove("is-drag-over");
    if (!ev.dataTransfer) return;
    const srcId = ev.dataTransfer.getData(TAB_DRAG_MIME);
    if (!srcId || srcId === p.id) return;
    ev.preventDefault();
    ev.stopPropagation();
    reorderDeckPages(store, client, srcId, p.id, deps);
  });

  return b;
}

export function renderPageTabsWithFolders(
  container: HTMLElement,
  store: AppStore,
  client: CyberdeckClient,
  deps: PageTabsDeps
): void {
  if (!outsideListenerBound) {
    outsideListenerBound = true;
    document.addEventListener("click", (ev) => {
      if (!openFolderId) return;
      const target = ev.target as HTMLElement | null;
      if (target && target.closest(".page-folder-group")) return;
      openFolderId = "";
      const menus = document.querySelectorAll<HTMLElement>(".page-folder-menu");
      for (let i = 0; i < menus.length; i++) {
        menus[i].classList.add("hidden");
      }
      const btns = document.querySelectorAll<HTMLElement>(".page-folder-btn");
      for (let i = 0; i < btns.length; i++) {
        btns[i].setAttribute("aria-expanded", "false");
      }
    });
    document.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape" && openFolderId) {
        openFolderId = "";
        const menus = document.querySelectorAll<HTMLElement>(".page-folder-menu");
        for (let i = 0; i < menus.length; i++) {
          menus[i].classList.add("hidden");
        }
        const btns = document.querySelectorAll<HTMLElement>(".page-folder-btn");
        for (let i = 0; i < btns.length; i++) {
          btns[i].setAttribute("aria-expanded", "false");
        }
      }
    });
  }

  const tabsCluster = container.parentElement;
  const prevScrollLeft = tabsCluster ? tabsCluster.scrollLeft : 0;
  container.innerHTML = "";
  const d = store.state.deck;
  if (!d || !Array.isArray(d.pages)) return;

  const pages = d.pages;
  const folders = Array.isArray(d.folders) ? d.folders : [];
  const folderIds = new Set(folders.map((f) => f.id));

  const pageIdxById = new Map<string, number>();
  for (let i = 0; i < pages.length; i++) {
    pageIdxById.set(pages[i].id, i);
  }

  const frag = document.createDocumentFragment();

  if (folders.length === 0) {
    for (let i = 0; i < pages.length; i++) {
      frag.appendChild(makePageTabButton(pages[i], i, store.state.activePageId, store, client, deps));
    }
    container.appendChild(frag);
    if (tabsCluster) tabsCluster.scrollLeft = prevScrollLeft;
    return;
  }

  const buildFolderMenuContent = (folder: PageFolder, depth: number): HTMLElement => {
    const list = document.createElement("div");
    list.className = "page-folder-items";

    const childPages = pages
      .filter((p) => p.folderId === folder.id)
      .sort(
        (a, b) =>
          sortOrderValue(a.order, pageIdxById.get(a.id) || 0) -
          sortOrderValue(b.order, pageIdxById.get(b.id) || 0)
      );
    for (const cp of childPages) {
      const btn = makePageTabButton(
        cp,
        pageIdxById.get(cp.id) || 0,
        store.state.activePageId,
        store,
        client,
        deps
      );
      btn.classList.add("in-folder");
      btn.addEventListener("click", () => {
        openFolderId = "";
      });
      list.appendChild(btn);
    }

    if (depth < 4) {
      const childFolders = folders
        .filter((f) => f.parentId === folder.id)
        .sort((a, b) => sortOrderValue(a.order, 0) - sortOrderValue(b.order, 0));
      for (const cf of childFolders) {
        const subWrap = document.createElement("div");
        subWrap.className = "page-subfolder-block";
        const subLbl = document.createElement("div");
        subLbl.className = "page-subfolder-label mono tiny muted";
        subLbl.appendChild(createIcon("folder", 12));
        const subTxt = document.createElement("span");
        subTxt.textContent = cf.title;
        subLbl.appendChild(subTxt);
        subWrap.appendChild(subLbl);
        subWrap.appendChild(buildFolderMenuContent(cf, depth + 1));
        list.appendChild(subWrap);
      }
    }

    return list;
  };

  type RootEntry =
    | { kind: "page"; order: number; page: PageDef; idx: number }
    | { kind: "folder"; order: number; folder: PageFolder };

  const rootEntries: RootEntry[] = [];
  for (let i = 0; i < pages.length; i++) {
    const p = pages[i];
    if (!p.folderId || !folderIds.has(p.folderId)) {
      rootEntries.push({
        kind: "page",
        order: sortOrderValue(p.order, i),
        page: p,
        idx: i,
      });
    }
  }
  const rootFolders = folders.filter((f) => !f.parentId || !folderIds.has(f.parentId));
  for (let i = 0; i < rootFolders.length; i++) {
    const f = rootFolders[i];
    rootEntries.push({
      kind: "folder",
      order: sortOrderValue(f.order, pages.length + i),
      folder: f,
    });
  }
  rootEntries.sort((a, b) => a.order - b.order);

  let expandedAnchor: { btn: HTMLButtonElement; menu: HTMLElement } | null = null;

  for (const entry of rootEntries) {
    if (entry.kind === "page") {
      frag.appendChild(
        makePageTabButton(entry.page, entry.idx, store.state.activePageId, store, client, deps)
      );
      continue;
    }

    const folder = entry.folder;
    const grp = document.createElement("div");
    grp.className = "page-folder-group";
    const isExpanded = openFolderId === folder.id;
    const containsActive = hasFolderContainsPage(
      folder.id,
      store.state.activePageId,
      folders,
      pages
    );

    const fBtn = document.createElement("button");
    fBtn.type = "button";
    fBtn.className = "btn tab-btn page-folder-btn" + (containsActive ? " active" : "");
    fBtn.setAttribute("aria-haspopup", "true");
    fBtn.setAttribute("aria-expanded", isExpanded ? "true" : "false");
    fBtn.appendChild(createIcon("folder", 14));
    const lbl = document.createElement("span");
    lbl.textContent = folder.title;
    fBtn.appendChild(lbl);
    fBtn.appendChild(createIcon("chevron-down", 13));

    const menu = document.createElement("div");
    menu.className = "page-folder-menu" + (isExpanded ? "" : " hidden");
    menu.setAttribute("role", "group");
    menu.setAttribute("aria-label", `${folder.title} pages`);
    menu.appendChild(buildFolderMenuContent(folder, 0));

    if (isExpanded) {
      expandedAnchor = { btn: fBtn, menu };
    }

    fBtn.onclick = (ev) => {
      ev.stopPropagation();
      const willOpen = openFolderId !== folder.id;
      openFolderId = willOpen ? folder.id : "";
      renderPageTabsWithFolders(container, store, client, deps);
    };

    grp.appendChild(fBtn);
    grp.appendChild(menu);
    frag.appendChild(grp);
  }

  container.appendChild(frag);
  if (tabsCluster) tabsCluster.scrollLeft = prevScrollLeft;

  if (expandedAnchor && window.innerWidth <= 640) {
    const rect = expandedAnchor.btn.getBoundingClientRect();
    const topbar = container.closest(".topbar");
    const fallbackTop = topbar ? Math.round(topbar.getBoundingClientRect().bottom + 4) : 124;
    const rawTop = rect.height > 0 ? Math.round(rect.bottom + 6) : fallbackTop;
    const topPx = Math.max(8, Math.min(window.innerHeight - 120, rawTop));
    expandedAnchor.menu.style.top = `${topPx}px`;
    expandedAnchor.menu.style.right = "auto";
    const measuredW = Math.round(expandedAnchor.menu.getBoundingClientRect().width || 220);
    const maxAllowedW = Math.max(120, window.innerWidth - 16);
    const menuW = Math.min(Math.max(180, measuredW), maxAllowedW);
    const rawLeft = rect.width > 0 ? Math.round(rect.left) : 8;
    const leftPx = Math.max(8, Math.min(Math.max(8, window.innerWidth - menuW - 8), rawLeft));
    expandedAnchor.menu.style.left = `${leftPx}px`;
  }
}
