import { DotShape } from "../../runtime/dotmatrix";
import { ThemePalette } from "../../runtime/theme";
import {
  AgentTileStatus,
  AudioRoutingProfile,
  MultiSpanWidget,
  TelemetrySnapshot,
  WebRTCAnswerResponse,
} from "../../runtime/types";
import { DraftState, MirrorViewState, ViewportProfile } from "../store";

export interface TileContextState {
  readonly telemetry: TelemetrySnapshot;
  readonly metricHistories: Record<string, number[]>;
  readonly agentTiles: Record<string, AgentTileStatus>;
  readonly feedbackResults: Record<string, { style: string; label: string }>;
  readonly toggleStates: Record<string, boolean>;
  readonly capabilities: Record<string, any>;
  readonly mediaState: any;
  readonly audioState: any;
  readonly audioProfiles: AudioRoutingProfile[];
  readonly activeAudioProfile: string;
  readonly notes: Array<{ id: string; text: string; createdAt: string }>;
  readonly files: Array<{ name: string; size: number }>;
  readonly feedData: any;
  readonly mirror: MirrorViewState;
  readonly ptyConnected: boolean;
  readonly ptyBuffer: string;
  readonly drafts: DraftState;
  readonly isUploading: boolean;
  readonly uploadStatus: string;
  readonly touchpadSens: number;
  readonly currentProfile: ViewportProfile;
}

export interface TileContextActions {
  vibrate(ms?: number): void;
  showToast(message: string, kind?: "info" | "error" | "ok"): void;
  dispatchWidgetAction(w: MultiSpanWidget): void;
  sendCommand(
    action: string,
    target: string,
    params?: Record<string, unknown>,
    cb?: (err: Error | null, data: any) => void,
    armToken?: string
  ): void;
  requestJSON(
    method: string,
    path: string,
    body: unknown,
    cb: (err: Error | null, status: number, data: any) => void,
    extraHeaders?: Record<string, string>
  ): void;
  uploadFile(
    path: string,
    file: File,
    cb: (err: Error | null, status: number, data: any) => void,
    extraHeaders?: Record<string, string>
  ): void;
  sendWebRTCOffer(
    req: { type: string; sdp: string; display?: string; w?: number; fps?: number; q?: number },
    cb: (err: Error | null, status: number, data: WebRTCAnswerResponse | null) => void
  ): void;
  authQuery(): string;
  patchTileById(id: string): void;
  patchTilesByType(type: string): void;
  scheduleRenderDeck(): void;
  connectPty(outEl: HTMLElement, btnEl: HTMLButtonElement): void;
  disconnectPty(): void;
  setMediaState(next: any): void;
  setAudioState(next: any): void;
  setAudioMasterMuted(muted: boolean): void;
  setAudioProfiles(profiles: AudioRoutingProfile[], activeId?: string): void;
  setActiveAudioProfile(profileId: string): void;
  setTouchpadSens(sens: number): void;
  setDraft(key: keyof DraftState, value: string): void;
  updateMirror(patch: Partial<MirrorViewState>): void;
  cleanupMirror(): void;
  setUploadState(isUploading: boolean, uploadStatus: string): void;
  setFiles(files: Array<{ name: string; size: number }>): void;
  syncVinylAnimation(): void;
}

export interface TileContextMeta {
  readonly theme: string;
  readonly palette: ThemePalette;
  readonly dotShape: DotShape;
}

export interface TileContext {
  readonly state: TileContextState;
  readonly actions: TileContextActions;
  readonly meta: TileContextMeta;
}

export interface TileRenderer {
  readonly types: readonly string[];
  build(w: MultiSpanWidget, ctx: TileContext): HTMLElement;
  patch?(el: HTMLElement, w: MultiSpanWidget, ctx: TileContext): boolean;
}

export function applyProfilePlacementAttrs(
  elTile: HTMLElement,
  w: MultiSpanWidget,
  profile: ViewportProfile
): void {
  elTile.style.gridColumn = `${w.col + 1} / span ${w.colSpan}`;
  elTile.style.gridRow = `${w.row + 1} / span ${w.rowSpan}`;
  if (w.profileOverrides && w.profileOverrides[profile] && !w.profileOverrides[profile].hidden) {
    elTile.dataset.profileOverride = "1";
  } else {
    delete elTile.dataset.profileOverride;
  }
}
