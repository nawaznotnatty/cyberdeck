import { DeckDef, PageDef, PageFolder } from "../runtime/types";
import { createIcon, setBtnContent } from "./icons";
import { showToast } from "./ui";

const PAGE_ROW_DRAG_MIME = "application/x-cyberdeck-editor-page-row";

export interface FolderPanelState {
  renamingFolderId: string;
  folderDraftTitle: string;
}

export interface FolderPanelDeps {
  getActivePageId(): string;
  setActivePageId(pageId: string): void;
  clearSelectedWidget(): void;
  onDeckChanged(): void;
  onRerender(): void;
}

function generateUniqueFolderId(cd: DeckDef, title: string): string {
  const used = new Set<string>((cd.folders || []).map((f) => f.id));
  const slug =
    title
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-+|-+$/g, "")
      .slice(0, 20) || "folder";
  let candidate = `folder-${slug}`;
  let n = 2;
  while (used.has(candidate)) {
    candidate = `folder-${slug}-${n}`;
    n++;
  }
  return candidate;
}

export function reorderCanonicalPages(
  cd: DeckDef,
  sourceId: string,
  targetId: string,
  deps: Pick<FolderPanelDeps, "onDeckChanged" | "onRerender">
): void {
  if (!Array.isArray(cd.pages) || sourceId === targetId) return;
  const fromIdx = cd.pages.findIndex((p) => p.id === sourceId);
  const toIdx = cd.pages.findIndex((p) => p.id === targetId);
  if (fromIdx < 0 || toIdx < 0 || fromIdx === toIdx) return;
  const nextPages = cd.pages.slice();
  const [moved] = nextPages.splice(fromIdx, 1);
  nextPages.splice(toIdx, 0, moved);
  for (let i = 0; i < nextPages.length; i++) {
    nextPages[i].order = i + 1;
  }
  cd.pages = nextPages;
  deps.onDeckChanged();
  deps.onRerender();
}

export function buildFolderManagerPanel(
  cd: DeckDef,
  activePage: PageDef | null,
  uiState: FolderPanelState,
  deps: FolderPanelDeps
): HTMLElement {
  const panel = document.createElement("div");
  panel.className = "folder-tree";
  panel.setAttribute("role", "region");
  panel.setAttribute("aria-label", "Pages and nested folders");

  const headRow = document.createElement("div");
  headRow.className = "modal-head";
  const titleSpan = document.createElement("span");
  titleSpan.className = "mono tiny";
  const strong = document.createElement("strong");
  strong.textContent = "PAGES & NESTED FOLDERS";
  titleSpan.appendChild(strong);
  if (activePage) {
    const pCols = activePage.columns || cd.columns || 6;
    const pRows = activePage.rows || cd.rows || 4;
    const dim = document.createElement("span");
    dim.className = "muted";
    dim.textContent = ` // ACTIVE: ${activePage.title} (${pCols}×${pRows})`;
    titleSpan.appendChild(dim);
  }
  headRow.appendChild(titleSpan);
  panel.appendChild(headRow);

  const folders: PageFolder[] = Array.isArray(cd.folders) ? cd.folders : [];
  const folderIds = new Set(folders.map((f) => f.id));

  const createRow = document.createElement("div");
  createRow.className = "editor-coords";

  const newTitleInp = document.createElement("input");
  newTitleInp.type = "text";
  newTitleInp.id = "editor-new-folder-title";
  newTitleInp.className = "input mono";
  newTitleInp.placeholder = "New folder title...";
  newTitleInp.setAttribute("aria-label", "New folder title");
  newTitleInp.value = uiState.folderDraftTitle;
  newTitleInp.addEventListener("input", () => {
    uiState.folderDraftTitle = newTitleInp.value;
  });

  const parentSel = document.createElement("select");
  parentSel.id = "editor-new-folder-parent";
  parentSel.className = "select-ctrl mono";
  parentSel.setAttribute("aria-label", "Parent folder");
  const rootOpt = document.createElement("option");
  rootOpt.value = "";
  rootOpt.textContent = "PARENT: (ROOT)";
  parentSel.appendChild(rootOpt);
  for (const f of folders) {
    const opt = document.createElement("option");
    opt.value = f.id;
    opt.textContent = `PARENT: ${f.title}`;
    parentSel.appendChild(opt);
  }

  const addFolderBtn = document.createElement("button");
  addFolderBtn.type = "button";
  addFolderBtn.id = "btn-editor-add-folder";
  addFolderBtn.className = "btn btn-pill";
  setBtnContent(addFolderBtn, "folder", "+ FOLDER");
  addFolderBtn.onclick = () => {
    const title = newTitleInp.value.trim();
    if (!title) {
      showToast("Enter a folder title", "error");
      return;
    }
    if (!Array.isArray(cd.folders)) cd.folders = [];
    const newFolder: PageFolder = {
      id: generateUniqueFolderId(cd, title),
      title,
      order: cd.folders.length + 1,
    };
    if (parentSel.value && folderIds.has(parentSel.value)) {
      newFolder.parentId = parentSel.value;
    }
    cd.folders.push(newFolder);
    uiState.folderDraftTitle = "";
    deps.onDeckChanged();
    deps.onRerender();
  };

  createRow.appendChild(newTitleInp);
  createRow.appendChild(parentSel);
  createRow.appendChild(addFolderBtn);
  panel.appendChild(createRow);

  if (folders.length > 0) {
    const treeList = document.createElement("div");
    treeList.className = "editor-list";
    const visited = new Set<string>();

    const renderFolderBranch = (folder: PageFolder, depth: number): void => {
      if (depth > 8 || visited.has(folder.id)) return;
      visited.add(folder.id);

      const row = document.createElement("div");
      row.className = "editor-row";
      row.style.marginLeft = `${Math.min(depth, 4) * 14}px`;

      const left = document.createElement("div");
      left.className = "editor-coords";
      left.appendChild(createIcon("folder", 16));

      if (uiState.renamingFolderId === folder.id) {
        const renameInp = document.createElement("input");
        renameInp.type = "text";
        renameInp.className = "input mono";
        renameInp.value = folder.title;
        renameInp.setAttribute("aria-label", `Rename folder ${folder.title}`);

        const saveBtn = document.createElement("button");
        saveBtn.type = "button";
        saveBtn.className = "btn btn-crimson btn-pill";
        saveBtn.textContent = "SAVE";
        saveBtn.onclick = () => {
          const nextTitle = renameInp.value.trim();
          if (!nextTitle) {
            showToast("Folder title cannot be empty", "error");
            return;
          }
          folder.title = nextTitle;
          uiState.renamingFolderId = "";
          deps.onDeckChanged();
          deps.onRerender();
        };

        const cancelBtn = document.createElement("button");
        cancelBtn.type = "button";
        cancelBtn.className = "btn btn-pill";
        cancelBtn.textContent = "CANCEL";
        cancelBtn.onclick = () => {
          uiState.renamingFolderId = "";
          deps.onRerender();
        };

        left.appendChild(renameInp);
        left.appendChild(saveBtn);
        left.appendChild(cancelBtn);
      } else {
        const titleEl = document.createElement("strong");
        titleEl.className = "mono tiny";
        titleEl.textContent = folder.title;
        const idTag = document.createElement("span");
        idTag.className = "tag mono";
        idTag.textContent = folder.parentId ? `SUB OF ${folder.parentId}` : "ROOT";
        left.appendChild(titleEl);
        left.appendChild(idTag);
      }

      const acts = document.createElement("div");
      acts.className = "editor-coords";

      const renameBtn = document.createElement("button");
      renameBtn.type = "button";
      renameBtn.className = "btn btn-pill";
      renameBtn.textContent = "RENAME";
      renameBtn.onclick = () => {
        uiState.renamingFolderId = folder.id;
        deps.onRerender();
      };

      const delBtn = document.createElement("button");
      delBtn.type = "button";
      delBtn.className = "btn btn-pill";
      setBtnContent(delBtn, "trash", "DELETE");
      delBtn.setAttribute("aria-label", `Delete folder ${folder.title}`);
      delBtn.onclick = () => {
        const parentOfDeleted = folder.parentId && folder.parentId !== folder.id ? folder.parentId : undefined;
        for (const f of cd.folders || []) {
          if (f.parentId === folder.id) {
            if (parentOfDeleted) f.parentId = parentOfDeleted;
            else delete f.parentId;
          }
        }
        for (const p of cd.pages || []) {
          if (p.folderId === folder.id) {
            delete p.folderId;
          }
        }
        cd.folders = (cd.folders || []).filter((f) => f.id !== folder.id);
        if (uiState.renamingFolderId === folder.id) uiState.renamingFolderId = "";
        deps.onDeckChanged();
        deps.onRerender();
      };

      acts.appendChild(renameBtn);
      acts.appendChild(delBtn);

      row.appendChild(left);
      row.appendChild(acts);
      treeList.appendChild(row);

      const children = folders.filter((f) => f.parentId === folder.id);
      for (const ch of children) {
        renderFolderBranch(ch, depth + 1);
      }
    };

    const roots = folders.filter((f) => !f.parentId || !folderIds.has(f.parentId));
    for (const rf of roots) {
      renderFolderBranch(rf, 0);
    }
    for (const f of folders) {
      if (!visited.has(f.id)) renderFolderBranch(f, 0);
    }
    panel.appendChild(treeList);
  }

  const pagesWrap = document.createElement("div");
  pagesWrap.className = "editor-list";
  const pages = Array.isArray(cd.pages) ? cd.pages : [];
  for (let i = 0; i < pages.length; i++) {
    const p = pages[i];
    const pRow = document.createElement("div");
    pRow.className = "editor-row";
    pRow.draggable = true;
    pRow.dataset.pageId = p.id;

    pRow.addEventListener("dragstart", (ev) => {
      if (!ev.dataTransfer) return;
      ev.dataTransfer.effectAllowed = "move";
      ev.dataTransfer.setData(PAGE_ROW_DRAG_MIME, p.id);
      ev.dataTransfer.setData("text/plain", p.id);
      pRow.style.opacity = "0.5";
    });
    pRow.addEventListener("dragend", () => {
      pRow.style.opacity = "";
    });
    pRow.addEventListener("dragover", (ev) => {
      if (!ev.dataTransfer) return;
      const hasPage = Array.prototype.indexOf.call(ev.dataTransfer.types, PAGE_ROW_DRAG_MIME) >= 0;
      if (!hasPage) return;
      ev.preventDefault();
      ev.dataTransfer.dropEffect = "move";
      pRow.style.borderColor = "var(--accent)";
    });
    pRow.addEventListener("dragleave", () => {
      pRow.style.borderColor = "";
    });
    pRow.addEventListener("drop", (ev) => {
      pRow.style.borderColor = "";
      if (!ev.dataTransfer) return;
      const srcId = ev.dataTransfer.getData(PAGE_ROW_DRAG_MIME);
      if (!srcId || srcId === p.id) return;
      ev.preventDefault();
      ev.stopPropagation();
      reorderCanonicalPages(cd, srcId, p.id, deps);
    });

    const left = document.createElement("div");
    left.className = "editor-coords";

    const isAct = activePage && activePage.id === p.id;
    const selBtn = document.createElement("button");
    selBtn.type = "button";
    selBtn.className = "btn btn-pill" + (isAct ? " btn-crimson" : "");
    selBtn.textContent = `${i + 1}. ${p.title}`;
    selBtn.setAttribute("aria-pressed", isAct ? "true" : "false");
    selBtn.onclick = () => {
      deps.setActivePageId(p.id);
      deps.clearSelectedWidget();
      deps.onDeckChanged();
      deps.onRerender();
    };
    left.appendChild(selBtn);

    const folderAssign = document.createElement("select");
    folderAssign.className = "select-ctrl mono";
    folderAssign.setAttribute("aria-label", `Assign folder for page ${p.title}`);
    const noneOpt = document.createElement("option");
    noneOpt.value = "";
    noneOpt.textContent = "FOLDER: (ROOT)";
    folderAssign.appendChild(noneOpt);
    for (const f of folders) {
      const fo = document.createElement("option");
      fo.value = f.id;
      fo.textContent = `FOLDER: ${f.title}`;
      if (p.folderId === f.id) fo.selected = true;
      folderAssign.appendChild(fo);
    }
    folderAssign.onchange = () => {
      if (folderAssign.value) p.folderId = folderAssign.value;
      else delete p.folderId;
      deps.onDeckChanged();
      deps.onRerender();
    };
    left.appendChild(folderAssign);

    const acts = document.createElement("div");
    acts.className = "editor-coords";

    const upBtn = document.createElement("button");
    upBtn.type = "button";
    upBtn.className = "btn btn-pill";
    upBtn.textContent = "UP";
    upBtn.disabled = i === 0;
    upBtn.setAttribute("aria-label", `Move page ${p.title} earlier`);
    upBtn.onclick = () => {
      if (i > 0) reorderCanonicalPages(cd, p.id, pages[i - 1].id, deps);
    };

    const downBtn = document.createElement("button");
    downBtn.type = "button";
    downBtn.className = "btn btn-pill";
    downBtn.textContent = "DOWN";
    downBtn.disabled = i === pages.length - 1;
    downBtn.setAttribute("aria-label", `Move page ${p.title} later`);
    downBtn.onclick = () => {
      if (i < pages.length - 1) reorderCanonicalPages(cd, p.id, pages[i + 1].id, deps);
    };

    acts.appendChild(upBtn);
    acts.appendChild(downBtn);

    pRow.appendChild(left);
    pRow.appendChild(acts);
    pagesWrap.appendChild(pRow);
  }
  panel.appendChild(pagesWrap);

  return panel;
}
