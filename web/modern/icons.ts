import { DOT_FONT } from "../runtime/dotmatrix";

/**
 * Pure monochrome inline SVG icon set (1.75px uniform stroke, zero emoji, zero external deps).
 */
const SVG_PATHS: Record<string, string> = {
  play: '<polygon points="7,4 20,12 7,20" fill="currentColor" stroke="none"/>',
  pause: '<rect x="6" y="4" width="4" height="16" fill="currentColor" stroke="none"/><rect x="14" y="4" width="4" height="16" fill="currentColor" stroke="none"/>',
  prev: '<rect x="5" y="5" width="2.5" height="14" fill="currentColor" stroke="none"/><polygon points="19,5 9,12 19,19" fill="currentColor" stroke="none"/>',
  next: '<rect x="16.5" y="5" width="2.5" height="14" fill="currentColor" stroke="none"/><polygon points="5,5 15,12 5,19" fill="currentColor" stroke="none"/>',
  volume: '<polygon points="4,9 8,9 13,5 13,19 8,15 4,15"/><path d="M16.5 8.5a5 5 0 0 1 0 7"/><path d="M19.5 6a8.5 8.5 0 0 1 0 12"/>',
  mute: '<polygon points="4,9 8,9 13,5 13,19 8,15 4,15"/><line x1="16.5" y1="9" x2="21.5" y2="15"/><line x1="21.5" y1="9" x2="16.5" y2="15"/>',
  lock: '<rect x="5" y="11" width="14" height="9" rx="2"/><path d="M8 11V8a4 4 0 0 1 8 0v3"/>',
  unlock: '<rect x="5" y="11" width="14" height="9" rx="2"/><path d="M8 11V8a4 4 0 0 1 7.6-1.7"/>',
  moon: '<path d="M19 14.5A7.5 7.5 0 1 1 9.5 5a6 6 0 0 0 9.5 9.5z"/>',
  sun: '<circle cx="12" cy="12" r="4"/><line x1="12" y1="2.5" x2="12" y2="5"/><line x1="12" y1="19" x2="12" y2="21.5"/><line x1="2.5" y1="12" x2="5" y2="12"/><line x1="19" y1="12" x2="21.5" y2="12"/><line x1="5.2" y1="5.2" x2="7" y2="7"/><line x1="17" y1="17" x2="18.8" y2="18.8"/><line x1="18.8" y1="5.2" x2="17" y2="7"/><line x1="7" y1="17" x2="5.2" y2="18.8"/>',
  eink: '<rect x="4" y="4" width="16" height="16" rx="2"/><path d="M4 12h16" stroke-dasharray="2 2"/><circle cx="12" cy="8" r="1.3" fill="currentColor" stroke="none"/><circle cx="12" cy="16" r="1.3" fill="currentColor" stroke="none"/>',
  clock: '<circle cx="12" cy="12" r="8.5"/><polyline points="12,7.5 12,12 15.5,14"/>',
  edit: '<path d="M4 20h4l10.5-10.5a2 2 0 0 0-2.8-2.8L5.2 17.2 4 20z"/><line x1="13.5" y1="6.5" x2="17.5" y2="10.5"/>',
  plus: '<line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/>',
  trash: '<path d="M4 7h16"/><path d="M9 7V4h6v3"/><path d="M6.5 7l1 13h9l1-13"/>',
  close: '<line x1="6" y1="6" x2="18" y2="18"/><line x1="18" y1="6" x2="6" y2="18"/>',
  save: '<path d="M5 4h11l3 3v13H5z"/><rect x="8" y="4" width="7" height="5"/><rect x="8" y="13" width="8" height="7"/>',
  upload: '<path d="M12 16V4"/><polyline points="7,9 12,4 17,9"/><path d="M4 17v2a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-2"/>',
  file: '<path d="M6 3h8l4 4v14H6z"/><polyline points="14,3 14,7 18,7"/>',
  mirror: '<rect x="3" y="4.5" width="18" height="12" rx="2"/><line x1="8" y1="20" x2="16" y2="20"/><line x1="12" y1="16.5" x2="12" y2="20"/>',
  terminal: '<polyline points="5,8 9.5,12 5,16"/><line x1="12" y1="16" x2="19" y2="16"/>',
  legacy: '<rect x="4" y="4" width="16" height="16" rx="2"/><line x1="4" y1="9" x2="20" y2="9"/><polyline points="8,14 10,16 14,12"/>',
  flip: '<polyline points="7,7 3,12 7,17"/><polyline points="17,7 21,12 17,17"/><line x1="12" y1="4" x2="12" y2="20" stroke-dasharray="2 2"/>',
  camera: '<path d="M4 8h4l2-2h4l2 2h4v11H4z"/><circle cx="12" cy="13.5" r="3"/>',
  sync: '<polyline points="17,4 20,7 17,10"/><path d="M4 11V9a2 2 0 0 1 2-2h14"/><polyline points="7,20 4,17 7,14"/><path d="M20 13v2a2 2 0 0 1-2 2H4"/>',
  qr: '<rect x="3" y="3" width="7" height="7"/><rect x="14" y="3" width="7" height="7"/><rect x="3" y="14" width="7" height="7"/><path d="M14 14h3v3h-3zM19 14h2v2M14 19h2v2M19 19h2v2"/>',
  shield: '<path d="M12 3l7 3v6c0 4.5-3 7.8-7 9-4-1.2-7-4.5-7-9V6z"/>',
  sliders: '<line x1="4" y1="6" x2="20" y2="6"/><circle cx="9" cy="6" r="2"/><line x1="4" y1="12" x2="20" y2="12"/><circle cx="15" cy="12" r="2"/><line x1="4" y1="18" x2="20" y2="18"/><circle cx="11" cy="18" r="2"/>',
  server: '<rect x="3" y="4" width="18" height="6" rx="1.5"/><rect x="3" y="14" width="18" height="6" rx="1.5"/><circle cx="7" cy="7" r="1" fill="currentColor" stroke="none"/><circle cx="7" cy="17" r="1" fill="currentColor" stroke="none"/>',
  folder: '<path d="M3 6a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
  activity: '<polyline points="22,12 18,12 15,20 9,4 6,12 2,12"/>',
  "eye-off": '<path d="M17.94 17.94A10.1 10.1 0 0 1 12 19c-6 0-9.5-7-9.5-7a17.6 17.6 0 0 1 4.1-5.1"/><path d="M9.9 5.2A9.8 9.8 0 0 1 12 5c6 0 9.5 7 9.5 7a17.6 17.6 0 0 1-2.5 3.6"/><line x1="3" y1="3" x2="21" y2="21"/>',
  copy: '<rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/>',
  layout: '<rect x="3" y="4" width="18" height="16" rx="2"/><line x1="9" y1="4" x2="9" y2="20"/><line x1="9" y1="12" x2="21" y2="12"/>',
  layers: '<polygon points="12,3 2,8 12,13 22,8"/><polyline points="2,13 12,18 22,13"/><polyline points="2,18 12,23 22,18"/>',
  "check-square": '<rect x="4" y="4" width="16" height="16" rx="2"/><polyline points="8.5,12.5 11,15 15.5,9.5"/>',
  bell: '<path d="M18 8a6 6 0 0 0-12 0c0 7-3 8.5-3 8.5h18s-3-1.5-3-8.5"/><path d="M13.7 20a2 2 0 0 1-3.4 0"/>',
  search: '<circle cx="11" cy="11" r="7"/><line x1="21" y1="21" x2="16.65" y2="16.65"/>',
  command: '<path d="M18 3a3 3 0 0 0-3 3v12a3 3 0 0 0 3 3 3 3 0 0 0 3-3 3 3 0 0 0-3-3H6a3 3 0 0 0-3 3 3 3 0 0 0 3 3 3 3 0 0 0 3-3V6a3 3 0 0 0-3-3 3 3 0 0 0-3 3 3 3 0 0 0 3 3h12a3 3 0 0 0 3-3 3 3 0 0 0-3-3z"/>',
  "chevron-down": '<polyline points="6,9 12,15 18,9"/>',
  "chevron-right": '<polyline points="9,6 15,12 9,18"/>',
  zap: '<polygon points="13,2 4,14 12,14 11,22 20,10 12,10"/>',
};

export const ICON_NAMES: readonly string[] = Object.freeze(Object.keys(SVG_PATHS));

export function createIcon(name: string, size = 18): SVGSVGElement {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("width", String(size));
  svg.setAttribute("height", String(size));
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.8");
  svg.setAttribute("stroke-linecap", "round");
  svg.setAttribute("stroke-linejoin", "round");
  svg.setAttribute("aria-hidden", "true");
  svg.classList.add("n-icon");
  svg.innerHTML = SVG_PATHS[name] || "";
  return svg;
}

/**
 * Generates a razor-sharp inline SVG circular dot-matrix wordmark (N-Dot style)
 * that inherits currentColor across Dark, Light, and E-Ink themes.
 */
export function createDotWordmark(text: string, dotRadius = 1.4, pitch = 3.6): SVGSVGElement {
  const chars = text.toUpperCase().split("");
  const cols = chars.length * 6 - 1;
  const w = Math.ceil(cols * pitch);
  const h = Math.ceil(7 * pitch);
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", `0 0 ${w} ${h}`);
  svg.setAttribute("height", "20");
  svg.setAttribute("width", String(Math.round((w / h) * 20)));
  svg.setAttribute("role", "img");
  svg.setAttribute("aria-label", text);
  svg.classList.add("n-wordmark-svg");

  const parts: string[] = [];
  for (let c = 0; c < chars.length; c++) {
    const g = DOT_FONT[chars[c]] || DOT_FONT[" "];
    for (let r = 0; r < 7; r++) {
      for (let x = 0; x < 5; x++) {
        if (g[r].charAt(x) === "1") {
          const cx = ((c * 6 + x) * pitch + pitch / 2).toFixed(1);
          const cy = (r * pitch + pitch / 2).toFixed(1);
          parts.push(`<circle cx="${cx}" cy="${cy}" r="${dotRadius}"/>`);
        }
      }
    }
  }
  svg.setAttribute("fill", "currentColor");
  svg.innerHTML = parts.join("");
  return svg;
}

export function setBtnContent(
  btn: HTMLElement,
  iconName: string,
  label: string,
  hideLabelOnMobile = false
): void {
  btn.innerHTML = "";
  btn.appendChild(createIcon(iconName, 16));
  const txt = document.createElement("span");
  if (hideLabelOnMobile) txt.className = "btn-label-mobile-hide";
  txt.textContent = label;
  btn.appendChild(txt);
}

/**
 * Circular N-Dot C-arc brand glyph matching assets/brand/cyberdeck-mark.svg.
 */
export function createBrandMark(size = 20): SVGSVGElement {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("viewBox", "0 0 32 32");
  svg.setAttribute("width", String(size));
  svg.setAttribute("height", String(size));
  svg.setAttribute("aria-hidden", "true");
  const parts: string[] = [];
  for (let i = 0; i < 9; i++) {
    const ang = ((42 + (318 - 42) * (i / 8)) * Math.PI) / 180;
    parts.push(`<circle cx="${(16 + Math.cos(ang) * 10).toFixed(1)}" cy="${(16 + Math.sin(ang) * 10).toFixed(1)}" r="2" fill="currentColor"/>`);
  }
  parts.push('<circle cx="18.2" cy="16" r="3.2" fill="#D71921"/>');
  svg.innerHTML = parts.join("");
  return svg;
}
