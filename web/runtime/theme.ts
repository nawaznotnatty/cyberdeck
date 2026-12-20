import type { DotShape } from "./dotmatrix";

export interface ThemePalette {
  fg: string;
  dim: string;
  grid: string;
  accent: string;
  clockDim: string;
  shape: DotShape;
}

export function getThemePalette(theme: string): ThemePalette {
  if (theme === "light") {
    return { fg: "#0A0A0A", dim: "#C8C8C0", grid: "#B8B8B0", accent: "#D71921", clockDim: "#E2E2DC", shape: "circle" };
  }
  if (theme === "braun") {
    return { fg: "#111110", dim: "#D0D1CA", grid: "#B8B9B2", accent: "#D71921", clockDim: "#E5E6E0", shape: "square" };
  }
  if (theme === "field") {
    return { fg: "#F0EFEA", dim: "#34342E", grid: "#3D3D37", accent: "#D71921", clockDim: "#282824", shape: "square" };
  }
  if (theme === "eink") {
    return { fg: "#000000", dim: "#CFCFCF", grid: "#888888", accent: "#D71921", clockDim: "#EFEFEF", shape: "square" };
  }
  return { fg: "#F4F4F4", dim: "#262626", grid: "#2E2E2E", accent: "#D71921", clockDim: "#1D1D1D", shape: "circle" };
}
