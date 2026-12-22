import { PageDef, WindowInfo } from "../runtime/types";

export type ContextPackId = "code" | "creative" | "media" | "browser";

export interface ContextStripAction {
  id: string;
  label: string;
  icon: string;
  action: "input.keyboard" | "media.cmd" | "audio.set" | "obs.cmd";
  target: string;
  params?: Record<string, unknown>;
}

export interface ContextPackDef {
  id: ContextPackId;
  label: string;
  matchHint: string;
  actions: ContextStripAction[];
}

export const CONTEXT_PACKS: Record<ContextPackId, ContextPackDef> = {
  code: {
    id: "code",
    label: "CODE EDITOR",
    matchHint: "VS Code / JetBrains / Neovim / Terminal",
    actions: [
      { id: "code-pal", label: "PALETTE", icon: "terminal", action: "input.keyboard", target: "", params: { key: "Ctrl+Shift+p" } },
      { id: "code-term", label: "TERM", icon: "terminal", action: "input.keyboard", target: "", params: { key: "Ctrl+grave" } },
      { id: "code-fmt", label: "FORMAT", icon: "edit", action: "input.keyboard", target: "", params: { key: "Ctrl+Shift+i" } },
      { id: "code-find", label: "SEARCH", icon: "sync", action: "input.keyboard", target: "", params: { key: "Ctrl+Shift+f" } },
      { id: "code-save", label: "SAVE", icon: "save", action: "input.keyboard", target: "", params: { key: "Ctrl+s" } },
      { id: "code-build", label: "BUILD", icon: "play", action: "input.keyboard", target: "", params: { key: "Ctrl+Shift+b" } },
    ],
  },
  creative: {
    id: "creative",
    label: "CREATIVE STUDIO",
    matchHint: "Blender / Krita / Photoshop / Figma",
    actions: [
      { id: "cr-undo", label: "UNDO", icon: "prev", action: "input.keyboard", target: "", params: { key: "Ctrl+z" } },
      { id: "cr-redo", label: "REDO", icon: "next", action: "input.keyboard", target: "", params: { key: "Ctrl+Shift+z" } },
      { id: "cr-zin", label: "ZOOM +", icon: "plus", action: "input.keyboard", target: "", params: { key: "Ctrl+plus" } },
      { id: "cr-zout", label: "ZOOM -", icon: "close", action: "input.keyboard", target: "", params: { key: "Ctrl+minus" } },
      { id: "cr-render", label: "RENDER", icon: "camera", action: "input.keyboard", target: "", params: { key: "F12" } },
      { id: "cr-save", label: "SAVE", icon: "save", action: "input.keyboard", target: "", params: { key: "Ctrl+s" } },
    ],
  },
  media: {
    id: "media",
    label: "TIMELINE & MEDIA",
    matchHint: "DaVinci / Premiere / YouTube / OBS",
    actions: [
      { id: "med-back", label: "-10S", icon: "prev", action: "media.cmd", target: "Seek", params: { value: -10 } },
      { id: "med-play", label: "PLAY/PAUSE", icon: "play", action: "media.cmd", target: "PlayPause", params: {} },
      { id: "med-fwd", label: "+10S", icon: "next", action: "media.cmd", target: "Seek", params: { value: 10 } },
      { id: "med-mark", label: "CUT/MARK", icon: "edit", action: "input.keyboard", target: "", params: { key: "m" } },
      { id: "med-rec", label: "OBS REC", icon: "camera", action: "obs.cmd", target: "record.toggle", params: {} },
      { id: "med-mute", label: "MUTE", icon: "mute", action: "audio.set", target: "master", params: { muted: true } },
    ],
  },
  browser: {
    id: "browser",
    label: "BROWSER & DOCS",
    matchHint: "Browser / Docs / Mail / Chat",
    actions: [
      { id: "br-back", label: "BACK", icon: "prev", action: "input.keyboard", target: "", params: { key: "Alt+Left" } },
      { id: "br-reload", label: "RELOAD", icon: "sync", action: "input.keyboard", target: "", params: { key: "Ctrl+r" } },
      { id: "br-find", label: "FIND", icon: "edit", action: "input.keyboard", target: "", params: { key: "Ctrl+f" } },
      { id: "br-newtab", label: "NEW TAB", icon: "plus", action: "input.keyboard", target: "", params: { key: "Ctrl+t" } },
      { id: "br-nexttab", label: "NEXT TAB", icon: "next", action: "input.keyboard", target: "", params: { key: "Ctrl+Tab" } },
      { id: "br-closetab", label: "CLOSE", icon: "close", action: "input.keyboard", target: "", params: { key: "Ctrl+w" } },
    ],
  },
};

export const CONTEXT_PACK_ORDER: ContextPackId[] = ["code", "creative", "media", "browser"];

export function detectContextPack(win?: WindowInfo | null, activePage?: PageDef | null): ContextPackId {
  const haystack = [
    win?.appId || "",
    win?.class || "",
    win?.title || "",
    activePage?.activeAppRule || "",
    activePage?.title || "",
  ]
    .join(" ")
    .toLowerCase();

  if (/(blender|krita|photoshop|gimp|inkscape|figma|aseprite|darktable)/.test(haystack)) {
    return "creative";
  }
  if (/(davinci|resolve|premiere|kdenlive|youtube|obs|vlc|mpv|spotify|audacity|timeline|media)/.test(haystack)) {
    return "media";
  }
  if (/(code|vscode|cursor|zed|neovim|nvim|vim|jetbrains|idea|pycharm|goland|rustrover|alacritty|kitty|wezterm|terminal|dev|ops)/.test(haystack)) {
    return "code";
  }
  if (/(firefox|chrome|chromium|brave|safari|edge|docs|notion|slack|thunderbird|mail)/.test(haystack)) {
    return "browser";
  }
  return "code";
}
