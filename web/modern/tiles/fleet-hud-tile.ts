import { drawSegmentedBar } from "../../runtime/dotmatrix";
import { AgentTileStatus, MultiSpanWidget } from "../../runtime/types";
import { playSound } from "../soundpack";
import { createEmptyState } from "../ui";
import { formatTokens } from "./agent-tile";
import { TileContext, TileRenderer } from "./context";

function sortLanes(tiles: AgentTileStatus[]): AgentTileStatus[] {
  const rank = (st: string): number => {
    const low = st.toLowerCase();
    if (low === "blocked" || low === "error") return 0;
    if (low === "running") return 1;
    if (low === "idle") return 2;
    return 3;
  };
  return tiles.slice().sort((a, b) => rank(a.state) - rank(b.state));
}

export function paintFleetHudCanvas(node: HTMLElement, ctx: TileContext): void {
  const bars = node.querySelectorAll<HTMLCanvasElement>('canvas[data-role="fleet-bar"]');
  for (let i = 0; i < bars.length; i++) {
    const b = bars[i];
    drawSegmentedBar(
      b,
      Number(b.dataset.progress) || 0,
      ctx.meta.palette.fg,
      ctx.meta.palette.dim,
      ctx.meta.palette.accent,
      b.dataset.critical === "1",
      16,
      ctx.meta.dotShape
    );
  }
}

export const fleetHudTilesRenderer: TileRenderer = {
  types: ["fleet_swimlane", "git_status"],
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement {
    const body = document.createElement("div");
    body.className = "tile-body tile-body-top";

    if (w.type === "git_status") {
      const g = ctx.state.gitStatus;
      const topRow = document.createElement("div");
      topRow.className = "git-top-row";

      const branchBox = document.createElement("div");
      branchBox.className = "git-branch-box";
      const branch = document.createElement("div");
      branch.className = "tile-val tile-val-sm mono";
      branch.textContent = g && g.available ? `${g.repo || "REPO"} // ${g.branch || "HEAD"}` : "GIT // OFFLINE";
      const meta = document.createElement("div");
      meta.className = "mono tiny muted";
      if (g && g.available) {
        const aheadBehind = `↑${g.ahead || 0} ↓${g.behind || 0}`;
        const churn = `+${g.insertions || 0} -${g.deletions || 0}`;
        meta.textContent = `${aheadBehind} · ${churn} · DIRTY ${g.dirtyFiles || 0}`;
      } else {
        meta.textContent = g?.error || "Awaiting read-only git snapshot";
      }
      branchBox.appendChild(branch);
      branchBox.appendChild(meta);

      const refreshBtn = document.createElement("button");
      refreshBtn.type = "button";
      refreshBtn.className = "btn btn-pill";
      refreshBtn.textContent = "SYNC";
      refreshBtn.onclick = () => {
        playSound("click");
        ctx.actions.requestJSON("GET", `/api/v1/git/status?widgetId=${encodeURIComponent(w.id)}`, null, (err, _st, data) => {
          if (err) {
            ctx.actions.showToast("Git status failed: " + err.message, "error");
            return;
          }
          if (data) ctx.actions.setGitStatus(data);
        });
      };

      topRow.appendChild(branchBox);
      topRow.appendChild(refreshBtn);
      body.appendChild(topRow);

      if (g && g.available && (g.lastCommit || g.lastSubject)) {
        const commitLine = document.createElement("div");
        commitLine.className = "mono tiny muted git-commit-line";
        commitLine.textContent = `${g.lastCommit || ""} ${g.lastSubject || ""}`.trim();
        body.appendChild(commitLine);
      }
      return body;
    }

    // fleet_swimlane
    const budget = ctx.state.agentBudget;
    const budgetCap = Number(w.config?.dailyBudgetUsd) || 10;
    const totalUsd = budget ? budget.totalCostUsd : 0;
    const totalTok = budget ? budget.totalTokens : 0;
    const pct = Math.min(100, (totalUsd / Math.max(0.01, budgetCap)) * 100);

    const budgetRow = document.createElement("div");
    budgetRow.className = "fleet-budget-row";
    const budgetTxt = document.createElement("div");
    budgetTxt.className = "mono tiny";
    budgetTxt.textContent = `DAILY BURN: ${formatTokens(totalTok)} TOK // $${totalUsd.toFixed(2)} / $${budgetCap.toFixed(0)}`;
    const budgetBar = document.createElement("canvas");
    budgetBar.className = "agent-seg-canvas";
    budgetBar.width = 280;
    budgetBar.height = 14;
    budgetBar.dataset.role = "fleet-bar";
    budgetBar.dataset.progress = String(pct);
    budgetBar.dataset.critical = pct >= 85 ? "1" : "0";
    budgetRow.appendChild(budgetTxt);
    budgetRow.appendChild(budgetBar);
    body.appendChild(budgetRow);

    const lanes = sortLanes(Object.values(ctx.state.agentTiles || {}));
    const list = document.createElement("div");
    list.className = "fleet-lanes-list";
    if (!lanes.length) {
      list.appendChild(createEmptyState("No active AI agent lanes reporting."));
    } else {
      for (const a of lanes.slice(0, 5)) {
        const stLow = String(a.state || "idle").toLowerCase();
        const isHot = stLow === "blocked" || stLow === "error";
        const row = document.createElement("div");
        row.className = "fleet-lane-row" + (isHot ? " is-hot" : "");

        const head = document.createElement("div");
        head.className = "fleet-lane-head mono tiny";
        const left = document.createElement("span");
        left.className = "list-row-left";
        const dot = document.createElement("span");
        dot.className = "live-dot" + (isHot || stLow === "running" ? " pulse" : " idle");
        const nm = document.createElement("strong");
        nm.textContent = String(a.agentName || a.tileId).toUpperCase();
        const sub = document.createElement("span");
        sub.className = "muted";
        sub.textContent = a.branch ? `${a.repo || ""}@${a.branch}` : a.model || "";
        left.appendChild(dot);
        left.appendChild(nm);
        if (sub.textContent) left.appendChild(sub);

        const badge = document.createElement("span");
        badge.className = "tag mono" + (isHot ? " tag-accent" : "");
        badge.textContent = stLow.toUpperCase();
        head.appendChild(left);
        head.appendChild(badge);

        const laneBar = document.createElement("canvas");
        laneBar.className = "agent-seg-canvas";
        laneBar.width = 240;
        laneBar.height = 12;
        laneBar.dataset.role = "fleet-bar";
        laneBar.dataset.progress = String(Math.max(0, Math.min(100, a.progress || 0)));
        laneBar.dataset.critical = isHot ? "1" : "0";

        row.appendChild(head);
        row.appendChild(laneBar);
        list.appendChild(row);
      }
    }
    body.appendChild(list);
    paintFleetHudCanvas(body, ctx);
    return body;
  },
};
