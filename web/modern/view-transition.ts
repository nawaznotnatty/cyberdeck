export type ViewTransitionType =
  | "page-switch"
  | "editor-toggle"
  | "theme-menu"
  | "theme-switch"
  | "aod-toggle"
  | "approval-toggle"
  | "shell-switch";

export interface ViewTransitionOptions {
  type?: ViewTransitionType;
  nextTheme?: string;
  immediate?: boolean;
}

interface ViewTransitionLike {
  ready?: Promise<unknown>;
  updateCallbackDone?: Promise<unknown>;
  finished?: Promise<unknown>;
}

let vtGen = 0;

export function prefersReducedMotion(): boolean {
  return Boolean(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);
}

export function canUseViewTransitions(nextTheme?: string): boolean {
  const docAny = document as Document & {
    startViewTransition?: (cb: () => void) => ViewTransitionLike;
  };
  if (typeof docAny.startViewTransition !== "function") return false;
  if (document.documentElement.getAttribute("data-theme") === "eink") return false;
  if (nextTheme === "eink") return false;
  if (prefersReducedMotion()) return false;
  if (document.hidden === true) return false;
  return true;
}

export function runViewTransition(mutateDom: () => void, opts?: ViewTransitionOptions): void {
  if (opts && opts.immediate) {
    mutateDom();
    return;
  }
  if (!canUseViewTransitions(opts?.nextTheme)) {
    mutateDom();
    return;
  }
  const myGen = ++vtGen;
  const root = document.documentElement;
  if (opts?.type) {
    root.dataset.vt = opts.type;
  } else {
    delete root.dataset.vt;
  }
  const docAny = document as Document & {
    startViewTransition: (cb: () => void) => ViewTransitionLike;
  };
  let ranMutate = false;
  try {
    const transition = docAny.startViewTransition(() => {
      ranMutate = true;
      mutateDom();
    });
    if (transition?.ready) {
      Promise.resolve(transition.ready).catch(() => {});
    }
    if (transition?.updateCallbackDone) {
      Promise.resolve(transition.updateCallbackDone).catch(() => {});
    }
    Promise.resolve(transition?.finished)
      .catch(() => {})
      .finally(() => {
        if (vtGen === myGen) {
          delete root.dataset.vt;
        }
      });
  } catch (_e) {
    if (vtGen === myGen) {
      delete root.dataset.vt;
    }
    if (!ranMutate) {
      mutateDom();
    }
  }
}
