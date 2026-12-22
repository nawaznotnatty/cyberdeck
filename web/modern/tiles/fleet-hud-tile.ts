import { drawSegmentedBar } from "../../runtime/dotmatrix";
import { AgentTileStatus, FleetDensity, MultiSpanWidget } from "../../runtime/types";
import { setBtnContent } from "../icons";
import { playSound } from "../soundpack";
import { FLEET_DENSITY_KEY, saveFleetDensity } from "../store";
import { createEmptyState } from "../ui";
import { copyAgentResumeContext, formatTokens } from "./agent-tile";
import { TileContext, TileRenderer } from "./context";

type FleetFilterKey = "all" | "hot" | "running" | "idle";

let activeFilter: FleetFilterKey = "all";
let activeDensity: FleetDensity = loadInitialDensity();

function loadInitialDensity(): FleetDensity {
  try {
    const v = localStorage.getItem(FLEET_DENSITY_KEY);
    if (v === "compact" || v === "detailed") return v;
  } catch (_e) {}
  return "detailed";
}

function laneCategory(st: string): "hot" | "running" | "idle" | "other" {
  const low = String(st || "").toLowerCase();
  if (low === "blocked" || low === "error") return "hot";
  if (low === "running") return "running";
  if (low === "idle") return "idle";
  return "other";
}

function sortLanes(tiles: AgentTileStatus[]): AgentTileStatus[] {
  const rank = (st: string): number => {
    const cat = laneCategory(st);
    if (cat === "hot") return 0;
    if (cat === "running") return 1;
    if (cat === "idle") return 2;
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
    const allLanes = sortLanes(Object.values(ctx.state.agentTiles || {}));
    let hotCount = 0;
    let runCount = 0;
    let idleCount = 0;
    for (const l of allLanes) {
      const cat = laneCategory(l.state);
      if (cat === "hot") hotCount++;
      else if (cat === "running") runCount++;
      else if (cat === "idle") idleCount++;
    }

    const triageBar = document.createElement("div");
    triageBar.className = "fleet-triage-bar";
    triageBar.setAttribute("role", "toolbar");
    triageBar.setAttribute("aria-label", "Fleet triage filters and density");

    const filterBtns: Array<{ key: FleetFilterKey; btn: HTMLButtonElement }> = [];
    const list = document.createElement("div");
    list.className = "fleet-lanes-list";

    const densityBtn = document.createElement("button");
    densityBtn.type = "button";
    densityBtn.className = "btn btn-pill fleet-density-btn";

    const syncTriageControls = () => {
      for (const item of filterBtns) {
        const isActive = activeFilter === item.key;
        item.btn.className =
          "btn btn-pill" + (isActive ? (item.key === "hot" ? " btn-crimson" : " btn-inverted") : "");
        item.btn.setAttribute("aria-pressed", isActive ? "true" : "false");
      }
      const isCompact = activeDensity === "compact";
      densityBtn.className = "btn btn-pill fleet-density-btn" + (isCompact ? " btn-inverted" : "");
      densityBtn.setAttribute("aria-pressed", isCompact ? "true" : "false");
      densityBtn.textContent = isCompact ? "COMPACT" : "DETAILED";
      densityBtn.title = isCompact ? "Switch to detailed lane rows" : "Switch to compact lane rows";
    };

    const renderLanes = () => {
      list.innerHTML = "";
      const filtered = allLanes.filter((a) => {
        if (activeFilter === "all") return true;
        return laneCategory(a.state) === activeFilter;
      });
      if (!allLanes.length) {
        list.appendChild(createEmptyState("No active AI agent lanes reporting."));
        return;
      }
      if (!filtered.length) {
        list.appendChild(createEmptyState("No agent lanes match this status filter."));
        return;
      }

      const isCompact = activeDensity === "compact";
      const frag = document.createDocumentFragment();
      for (const a of filtered) {
        const stLow = String(a.state || "idle").toLowerCase();
        const isHot = stLow === "blocked" || stLow === "error";
        const row = document.createElement("div");
        row.className = "fleet-lane-row" + (isCompact ? " is-compact" : "") + (isHot ? " is-hot" : "");

        const head = document.createElement("div");
        head.className = "fleet-lane-head mono tiny";
        head.style.flexWrap = "wrap";

        const left = document.createElement("span");
        left.className = "list-row-left";
        const dot = document.createElement("span");
        dot.className = "live-dot" + (isHot || stLow === "running" ? " pulse" : " idle");
        dot.setAttribute("aria-hidden", "true");
        const nm = document.createElement("strong");
        nm.textContent = String(a.agentName || a.tileId).toUpperCase();
        left.appendChild(dot);
        left.appendChild(nm);

        if (!isCompact) {
          const sub = document.createElement("span");
          sub.className = "muted";
          sub.textContent = a.branch ? `${a.repo || ""}@${a.branch}` : a.model || "";
          if (sub.textContent) left.appendChild(sub);
        }

        const right = document.createElement("span");
        right.style.display = "inline-flex";
        right.style.alignItems = "center";
        right.style.gap = "6px";
        right.style.flexShrink = "0";

        const badge = document.createElement("span");
        badge.className = "tag mono" + (isHot ? " tag-accent" : "");
        badge.textContent = isCompact ? `${stLow.toUpperCase()} ${Math.round(a.progress || 0)}%` : stLow.toUpperCase();

        const copyBtn = document.createElement("button");
        copyBtn.type = "button";
        copyBtn.className = "btn btn-pill";
        setBtnContent(copyBtn, "copy", "RESUME");
        copyBtn.title = "Copy resume context prompt";
        copyBtn.onclick = () => {
          playSound("click");
          copyAgentResumeContext(a, ctx.actions.showToast);
        };

        right.appendChild(badge);
        right.appendChild(copyBtn);
        head.appendChild(left);
        head.appendChild(right);
        row.appendChild(head);

        if (!isCompact) {
          if (a.message || a.currentTool) {
            const meta = document.createElement("div");
            meta.className = "mono tiny muted agent-msg";
            meta.textContent = [a.currentTool ? `TOOL:${a.currentTool}` : "", a.message || ""].filter(Boolean).join(" · ");
            row.appendChild(meta);
          }

          const laneBar = document.createElement("canvas");
          laneBar.className = "agent-seg-canvas";
          laneBar.width = 240;
          laneBar.height = 12;
          laneBar.dataset.role = "fleet-bar";
          laneBar.dataset.progress = String(Math.max(0, Math.min(100, a.progress || 0)));
          laneBar.dataset.critical = isHot ? "1" : "0";
          row.appendChild(laneBar);

          if (Array.isArray(a.steps) && a.steps.length) {
            const stepsBox = document.createElement("div");
            stepsBox.className = "agent-steps";
            for (const step of a.steps.slice(-2)) {
              const sr = document.createElement("div");
              sr.className = "agent-step-row mono tiny";
              const sl = document.createElement("span");
              sl.className = "list-row-name";
              sl.textContent = step.label;
              const ss = document.createElement("span");
              ss.className = "agent-step-st";
              ss.textContent = String(step.status || "info").toUpperCase();
              sr.appendChild(sl);
              sr.appendChild(ss);
              stepsBox.appendChild(sr);
            }
            row.appendChild(stepsBox);
          }
        }

        frag.appendChild(row);
      }
      list.appendChild(frag);
      paintFleetHudCanvas(body, ctx);
    };

    const filterDefs: Array<{ key: FleetFilterKey; label: string; count: number }> = [
      { key: "all", label: "ALL", count: allLanes.length },
      { key: "hot", label: "BLOCKED/ERR", count: hotCount },
      { key: "running", label: "RUNNING", count: runCount },
      { key: "idle", label: "IDLE", count: idleCount },
    ];
    for (const fd of filterDefs) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.textContent = `${fd.label} (${fd.count})`;
      btn.onclick = () => {
        playSound("click");
        activeFilter = fd.key;
        syncTriageControls();
        renderLanes();
      };
      filterBtns.push({ key: fd.key, btn });
      triageBar.appendChild(btn);
    }

    densityBtn.onclick = () => {
      playSound("click");
      activeDensity = activeDensity === "compact" ? "detailed" : "compact";
      saveFleetDensity(activeDensity);
      syncTriageControls();
      renderLanes();
    };
    triageBar.appendChild(densityBtn);
    body.appendChild(triageBar);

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

    body.appendChild(list);
    syncTriageControls();
    renderLanes();
    paintFleetHudCanvas(body, ctx);
    return body;
  },
};
