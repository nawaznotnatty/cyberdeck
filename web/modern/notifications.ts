import { NotificationItem, NotificationSeverity } from "../runtime/types";
import { createIcon, setBtnContent } from "./icons";
import {
  AppStore,
  appendNotification,
  clearNotifications,
  markAllNotificationsRead,
} from "./store";
import { createEmptyState, registerNotificationSink, syncBackgroundInert } from "./ui";

export interface NotificationsController {
  push(entry: {
    severity: NotificationSeverity;
    title: string;
    detail?: string;
    source?: string;
  }): void;
  open(): void;
  close(): void;
  toggle(): void;
  isOpen(): boolean;
  renderBadge(): void;
  renderDrawer(): void;
  initListeners(): void;
}

let nextNotifSeq = 1;

function formatClockTime(iso: string): string {
  const d = new Date(iso);
  if (isNaN(d.getTime())) return "--:--";
  const hh = String(d.getHours()).padStart(2, "0");
  const mm = String(d.getMinutes()).padStart(2, "0");
  const ss = String(d.getSeconds()).padStart(2, "0");
  return `${hh}:${mm}:${ss}`;
}

export function createNotificationsController(store: AppStore): NotificationsController {
  let severityFilter: "all" | NotificationSeverity = "all";
  let lastFocused: HTMLElement | null = null;
  let clearConfirmArmed = false;

  const getDrawer = (): HTMLElement | null => document.getElementById("notifications-drawer");

  const isOpen = (): boolean => {
    const d = getDrawer();
    return Boolean(d && !d.classList.contains("hidden"));
  };

  const renderBadge = (): void => {
    const badge = document.getElementById("notifications-badge");
    const btn = document.getElementById("btn-notifications");
    const menuDot = document.getElementById("deck-menu-dot");
    const unread = store.state.notifications.reduce((acc, n) => acc + (n.read ? 0 : 1), 0);
    if (badge) {
      if (unread > 0) {
        badge.textContent = unread > 99 ? "99+" : String(unread);
        badge.classList.remove("hidden");
      } else {
        badge.textContent = "";
        badge.classList.add("hidden");
      }
    }
    if (menuDot) {
      menuDot.classList.toggle("hidden", unread <= 0);
    }
    if (btn) {
      btn.setAttribute(
        "aria-label",
        unread > 0 ? `Notifications (${unread} unread)` : "Notifications"
      );
    }
  };

  const renderDrawer = (): void => {
    const drawer = getDrawer();
    if (!drawer) return;
    const listHost = document.getElementById("notifications-list");
    const filterHost = document.getElementById("notifications-filters");
    const countEl = document.getElementById("notifications-count");

    const all = store.state.notifications;
    const unreadCount = all.reduce((acc, n) => acc + (n.read ? 0 : 1), 0);
    if (countEl) {
      countEl.textContent = `${all.length} TOTAL // ${unreadCount} UNREAD`;
    }

    const readAllBtn = document.getElementById("btn-notif-read-all") as HTMLButtonElement | null;
    if (readAllBtn) {
      readAllBtn.disabled = unreadCount === 0;
    }
    const clearBtn = document.getElementById("btn-notif-clear") as HTMLButtonElement | null;
    if (clearBtn) {
      if (all.length === 0) clearConfirmArmed = false;
      clearBtn.disabled = all.length === 0;
      setBtnContent(clearBtn, "trash", clearConfirmArmed ? "CONFIRM CLEAR" : "CLEAR");
      clearBtn.classList.toggle("btn-crimson", clearConfirmArmed);
    }

    if (filterHost) {
      filterHost.innerHTML = "";
      const filters: Array<["all" | NotificationSeverity, string]> = [
        ["all", "ALL"],
        ["alert", "ALERT"],
        ["error", "ERR"],
        ["ok", "OK"],
        ["info", "INFO"],
      ];
      for (const [val, label] of filters) {
        const b = document.createElement("button");
        b.type = "button";
        b.className = "btn btn-pill notif-filter-btn" + (severityFilter === val ? " btn-inverted" : "");
        b.textContent = label;
        b.setAttribute("aria-pressed", severityFilter === val ? "true" : "false");
        b.onclick = () => {
          severityFilter = val;
          renderDrawer();
        };
        filterHost.appendChild(b);
      }
    }

    if (!listHost) return;
    listHost.innerHTML = "";

    const filtered =
      severityFilter === "all" ? all : all.filter((n) => n.severity === severityFilter);

    if (!filtered.length) {
      listHost.appendChild(
        createEmptyState(
          all.length === 0
            ? "No notifications yet."
            : `No ${severityFilter.toUpperCase()} notifications.`
        )
      );
      return;
    }

    const frag = document.createDocumentFragment();
    for (const item of filtered) {
      const row = document.createElement("div");
      row.className =
        "notif-row" +
        (item.read ? " is-read" : " is-unread") +
        (item.severity === "error" || item.severity === "alert" ? " is-hot" : "");

      const top = document.createElement("div");
      top.className = "notif-row-head mono tiny";

      const left = document.createElement("span");
      left.className = "notif-row-meta";
      const dot = document.createElement("span");
      dot.className =
        "live-dot" +
        (item.severity === "error" || item.severity === "alert"
          ? ""
          : item.read
            ? " idle"
            : " toast-dot-ok");
      dot.setAttribute("aria-hidden", "true");
      left.appendChild(dot);

      const sev = document.createElement("span");
      sev.className = "tag mono" + (item.severity === "alert" || item.severity === "error" ? " tag-accent" : "");
      sev.textContent = item.severity.toUpperCase();
      left.appendChild(sev);

      if (item.source) {
        const src = document.createElement("span");
        src.className = "muted";
        src.textContent = item.source.toUpperCase();
        left.appendChild(src);
      }

      const timeEl = document.createElement("span");
      timeEl.className = "muted";
      timeEl.textContent = formatClockTime(item.at);

      top.appendChild(left);
      top.appendChild(timeEl);

      const title = document.createElement("div");
      title.className = "notif-row-title mono";
      title.textContent = item.title;

      row.appendChild(top);
      row.appendChild(title);

      if (item.detail) {
        const detail = document.createElement("div");
        detail.className = "notif-row-detail mono tiny muted";
        detail.textContent = item.detail;
        row.appendChild(detail);
      }

      if (!item.read) {
        row.onclick = () => {
          item.read = true;
          renderBadge();
          renderDrawer();
        };
      }

      frag.appendChild(row);
    }
    listHost.appendChild(frag);
  };

  const push = (entry: {
    severity: NotificationSeverity;
    title: string;
    detail?: string;
    source?: string;
  }): void => {
    const title = String(entry.title || "").trim();
    if (!title) return;
    const item: NotificationItem = {
      id: "notif-" + Date.now() + "-" + nextNotifSeq++,
      at: new Date().toISOString(),
      severity: entry.severity || "info",
      title,
      detail: entry.detail ? String(entry.detail) : undefined,
      read: isOpen(),
      source: entry.source ? String(entry.source) : undefined,
    };
    appendNotification(store.state, item);
    renderBadge();
    if (isOpen()) renderDrawer();
  };

  const open = (): void => {
    const drawer = getDrawer();
    if (!drawer) return;
    clearConfirmArmed = false;
    lastFocused = document.activeElement as HTMLElement | null;
    renderDrawer();
    drawer.classList.remove("hidden");
    syncBackgroundInert();
    const closeBtn = document.getElementById("btn-notif-close");
    if (closeBtn) closeBtn.focus();
  };

  const close = (): void => {
    const drawer = getDrawer();
    if (!drawer || drawer.classList.contains("hidden")) return;
    clearConfirmArmed = false;
    drawer.classList.add("hidden");
    syncBackgroundInert();
    if (lastFocused && typeof lastFocused.focus === "function") {
      lastFocused.focus();
    } else {
      const btn = document.getElementById("btn-notifications");
      if (btn) btn.focus();
    }
    lastFocused = null;
  };

  const toggle = (): void => {
    if (isOpen()) close();
    else open();
  };

  const initListeners = (): void => {
    registerNotificationSink((entry) => push(entry));

    const btn = document.getElementById("btn-notifications");
    if (btn) {
      btn.innerHTML = "";
      btn.appendChild(createIcon("bell", 16));
      const lbl = document.createElement("span");
      lbl.textContent = "ALERTS";
      btn.appendChild(lbl);
      const badge = document.createElement("span");
      badge.id = "notifications-badge";
      badge.className = "notif-badge mono hidden";
      badge.setAttribute("aria-hidden", "true");
      btn.appendChild(badge);
      btn.onclick = () => toggle();
    }

    const closeBtn = document.getElementById("btn-notif-close");
    if (closeBtn) {
      setBtnContent(closeBtn, "close", "CLOSE");
      closeBtn.onclick = () => close();
    }

    const readAllBtn = document.getElementById("btn-notif-read-all");
    if (readAllBtn) {
      setBtnContent(readAllBtn, "check-square", "MARK READ");
      readAllBtn.onclick = () => {
        markAllNotificationsRead(store.state);
        renderBadge();
        renderDrawer();
      };
    }

    const clearBtn = document.getElementById("btn-notif-clear");
    if (clearBtn) {
      setBtnContent(clearBtn, "trash", "CLEAR");
      clearBtn.onclick = () => {
        if (!store.state.notifications.length) return;
        if (!clearConfirmArmed) {
          clearConfirmArmed = true;
          renderDrawer();
          return;
        }
        clearConfirmArmed = false;
        clearNotifications(store.state);
        renderBadge();
        renderDrawer();
      };
    }

    const drawer = getDrawer();
    if (drawer) {
      drawer.addEventListener("click", (ev) => {
        if (ev.target === drawer) close();
      });
    }

    document.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape" && isOpen()) {
        close();
      }
    });

    renderBadge();
  };

  return {
    push,
    open,
    close,
    toggle,
    isOpen,
    renderBadge,
    renderDrawer,
    initListeners,
  };
}
