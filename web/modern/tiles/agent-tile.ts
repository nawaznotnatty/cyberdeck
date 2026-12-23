import { drawSegmentedBar } from "../../runtime/dotmatrix";
import { AgentTileStatus, MultiSpanWidget } from "../../runtime/types";
import { setBtnContent } from "../icons";
import { copyTextToClipboard } from "../ui";
import { TileContext, TileRenderer } from "./context";

export function formatTokens(n: number): string {
  if (n >= 1000000) return (n / 1000000).toFixed(1) + "M";
  if (n >= 1000) return (n / 1000).toFixed(1) + "K";
  return String(n);
}

export function agentLaneCategory(st: string): "hot" | "running" | "idle" | "other" {
  const low = String(st || "").toLowerCase();
  if (low === "blocked" || low === "error") return "hot";
  if (low === "running") return "running";
  if (low === "idle") return "idle";
  return "other";
}

export function sortAgentLanes(tiles: AgentTileStatus[]): AgentTileStatus[] {
  const rank = (st: string): number => {
    const cat = agentLaneCategory(st);
    if (cat === "hot") return 0;
    if (cat === "running") return 1;
    if (cat === "idle") return 2;
    return 3;
  };
  return tiles.slice().sort((a, b) => rank(a.state) - rank(b.state));
}

export function formatAgentResumeContext(a: AgentTileStatus): string {
  const name = a.agentName || a.tileId;
  const repo = a.repo || "local";
  const branch = a.branch || "HEAD";
  const tool = a.currentTool || "-";
  const last = a.message || "";
  return `[Agent] ${name} (${a.state}) | Repo: ${repo}@${branch} | Tool: ${tool} | Last: ${last}`;
}

export function copyAgentResumeContext(
  a: AgentTileStatus,
  showToast: (msg: string, kind?: "info" | "error" | "ok") => void
): void {
  copyTextToClipboard(formatAgentResumeContext(a));
  showToast("Copied resume context", "ok");
}

export function paintAgentTileCanvas(node: HTMLElement, ctx: TileContext): void {
  const bar = node.querySelector<HTMLCanvasElement>('canvas[data-role="agent-bar"]');
  if (!bar) return;
  drawSegmentedBar(
    bar,
    Number(bar.dataset.progress) || 0,
    ctx.meta.palette.fg,
    ctx.meta.palette.dim,
    ctx.meta.palette.accent,
    bar.dataset.critical === "1",
    20,
    ctx.meta.dotShape
  );
}

export const agentTileRenderer: TileRenderer = {
  types: ["agent_status"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body tile-body-top";

    const st: AgentTileStatus = ctx.state.agentTiles[w.id] || {
      tileId: w.id,
      state: String(w.config?.state || "idle"),
      progress: 0,
      message: String(w.config?.message || "Ready"),
      badge: "",
    };
    const isHot = st.state === "blocked" || st.state === "error";
    const isRun = st.state === "running";

    const sRow = document.createElement("div");
    sRow.className = "agent-state-row";
    sRow.style.flexWrap = "wrap";
    const dot = document.createElement("span");
    dot.className = "live-dot" + (isHot ? " pulse" : isRun ? " pulse" : " idle");
    dot.setAttribute("aria-hidden", "true");
    const sLine = document.createElement("div");
    sLine.className = "tile-val tile-val-sm";
    sLine.textContent = st.state.toUpperCase();
    sRow.appendChild(dot);
    sRow.appendChild(sLine);
    if (st.badge) {
      const bg = document.createElement("span");
      bg.className = "mono agent-badge-text" + (isHot ? " hot" : "");
      bg.textContent = "// " + st.badge;
      sRow.appendChild(bg);
    }
    const resumeBtn = document.createElement("button");
    resumeBtn.type = "button";
    resumeBtn.className = "btn btn-pill";
    resumeBtn.style.marginLeft = "auto";
    setBtnContent(resumeBtn, "copy", "RESUME");
    resumeBtn.title = "Copy resume context prompt";
    resumeBtn.onclick = () => {
      copyAgentResumeContext(st, ctx.actions.showToast);
    };
    sRow.appendChild(resumeBtn);
    body.appendChild(sRow);

    const metaParts: string[] = [];
    if (st.agentName) metaParts.push(st.agentName);
    if (st.model) metaParts.push(st.model);
    if (st.branch) metaParts.push(st.repo ? `${st.repo}@${st.branch}` : st.branch);
    if (st.currentTool) metaParts.push(`TOOL:${st.currentTool}`);
    if (metaParts.length) {
      const mRow = document.createElement("div");
      mRow.className = "mono tiny agent-meta-row";
      mRow.textContent = metaParts.join(" · ");
      body.appendChild(mRow);
    }

    if (st.tokensUsed || st.costUsd) {
      const tokStr = st.tokensUsed
        ? `${formatTokens(st.tokensUsed)}${st.tokenLimit ? "/" + formatTokens(st.tokenLimit) : ""} TOK`
        : "";
      const costStr = st.costUsd ? `$${st.costUsd.toFixed(2)}` : "";
      const tRow = document.createElement("div");
      tRow.className = "mono tiny muted";
      tRow.textContent = [tokStr, costStr].filter(Boolean).join(" // ");
      body.appendChild(tRow);
    }

    const msg = document.createElement("div");
    msg.className = "prose-line muted agent-msg";
    msg.textContent = st.message || "";
    const bar = document.createElement("canvas");
    bar.className = "agent-seg-canvas";
    bar.width = 360;
    bar.height = 18;
    bar.dataset.role = "agent-bar";
    bar.dataset.progress = String(Math.max(0, Math.min(100, st.progress || 0)));
    bar.dataset.critical = isHot ? "1" : "0";
    body.appendChild(msg);
    body.appendChild(bar);

    if (Array.isArray(st.steps) && st.steps.length) {
      const stepsBox = document.createElement("div");
      stepsBox.className = "agent-steps";
      const frag = document.createDocumentFragment();
      for (const step of st.steps.slice(-5)) {
        const sr = document.createElement("div");
        sr.className = "agent-step-row";
        const sd = document.createElement("span");
        const sLow = String(step.status || "info").toLowerCase();
        sd.className = "list-dot" + (sLow === "error" ? " down" : sLow === "running" ? "" : " muted-dot");
        const sl = document.createElement("span");
        sl.className = "list-row-name prose-line-sm";
        sl.textContent = step.label;
        const ss = document.createElement("span");
        ss.className = "agent-step-st mono tiny micro-demoted" + (sLow === "error" ? " hot" : "");
        ss.textContent = sLow.toUpperCase();
        sr.appendChild(sd);
        sr.appendChild(sl);
        sr.appendChild(ss);
        frag.appendChild(sr);
      }
      stepsBox.appendChild(frag);
      body.appendChild(stepsBox);
    }
    return body;
  },
};
