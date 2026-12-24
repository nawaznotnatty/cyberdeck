import { MultiSpanWidget, SnippetDef } from "../../runtime/types";
import { createIcon, setBtnContent } from "../icons";
import { playSound } from "../soundpack";
import { createEmptyState } from "../ui";
import { TileContext, TileRenderer } from "./context";

function isShellSnippet(s: SnippetDef): boolean {
  if (s.shell) return true;
  if (Array.isArray(s.tags)) {
    return s.tags.indexOf("shell") >= 0;
  }
  return false;
}

export const snippetTileRenderer: TileRenderer = {
  types: ["snippet_vault"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body tile-body-top snippet-body";

    const deckSnippets = ctx.state.snippets || [];
    const cfgSnippets = Array.isArray(w.config?.snippets) ? (w.config?.snippets as SnippetDef[]) : [];
    const snippets = deckSnippets.length ? deckSnippets : cfgSnippets;

    const headRow = document.createElement("div");
    headRow.className = "snippet-head-row";
    const countTag = document.createElement("span");
    countTag.className = "tag mono";
    countTag.textContent = `${snippets.length} SNIPPETS`;

    const qrBtn = document.createElement("button");
    qrBtn.type = "button";
    qrBtn.className = "btn btn-pill";
    setBtnContent(qrBtn, "qr", "QR SHARE");
    qrBtn.onclick = () => {
      playSound("click");
      ctx.actions.openQRShareModal({ text: ctx.state.drafts.clip || "" });
    };
    headRow.appendChild(countTag);
    headRow.appendChild(qrBtn);
    body.appendChild(headRow);

    const list = document.createElement("div");
    list.className = "snippet-list";

    if (!snippets.length) {
      list.appendChild(createEmptyState("No pinned snippets in deck.snippets."));
    } else {
      for (const s of snippets.slice(0, 8)) {
        const shell = isShellSnippet(s);
        const row = document.createElement("div");
        row.className = "snippet-row";

        const info = document.createElement("div");
        info.className = "snippet-info";
        const title = document.createElement("div");
        title.className = "mono tiny snippet-title";
        title.textContent = s.title;
        const preview = document.createElement("div");
        preview.className = "mono tiny muted snippet-preview";
        preview.textContent = (shell ? "[SHELL] " : "") + s.body.slice(0, 48);
        info.appendChild(title);
        info.appendChild(preview);

        const acts = document.createElement("div");
        acts.className = "snippet-row-acts";

        const injBtn = document.createElement("button");
        injBtn.type = "button";
        const isArmed = Boolean(ctx.state.armToken);
        injBtn.className = "btn btn-pill" + (shell && isArmed ? " btn-crimson" : "");
        injBtn.textContent = shell ? (isArmed ? "RUN SHELL" : "LOCKED (ARM)") : "INJECT";
        injBtn.disabled = shell && !isArmed;
        injBtn.title = shell && !isArmed ? "Switch topbar LOCKED -> ARMED to run shell snippets" : "";
        injBtn.onclick = () => {
          const armTok = ctx.state.armToken;
          if (shell && !armTok) {
            playSound("alert");
            ctx.actions.showToast("Shell snippet requires LOCKED -> ARMED (ops:admin)", "error");
            return;
          }
          playSound(shell ? "arm" : "click");
          ctx.actions.vibrate(15);
          ctx.actions.injectSnippet(s.id, shell ? armTok : undefined, (err) => {
            if (shell && armTok) ctx.actions.resetArmUI();
            if (err) {
              ctx.actions.showToast("Snippet inject failed: " + err.message, "error");
              return;
            }
            ctx.actions.showToast(`Injected "${s.title}"`, "ok");
          });
        };

        const shareBtn = document.createElement("button");
        shareBtn.type = "button";
        shareBtn.className = "btn btn-circle";
        shareBtn.setAttribute("aria-label", `Share ${s.title} via QR`);
        shareBtn.title = "Share snippet via QR";
        shareBtn.innerHTML = "";
        shareBtn.appendChild(createIcon("qr", 16));
        shareBtn.onclick = () => {
          playSound("click");
          ctx.actions.openQRShareModal({ text: s.body });
        };

        acts.appendChild(injBtn);
        acts.appendChild(shareBtn);
        row.appendChild(info);
        row.appendChild(acts);
        list.appendChild(row);
      }
    }

    body.appendChild(list);
    return body;
  },
};
