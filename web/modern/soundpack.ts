/**
 * Zero-asset synthesized Web Audio tactile soundpack:
 * mechanical key clicks, Braun rotary ticks, split-flap clacks, and safety arm tones.
 * Opt-in only (persisted in localStorage under "cyberdeck_soundpack").
 */

export type SoundKind = "click" | "tick" | "clack" | "arm" | "alert";

export const SOUNDPACK_KEY = "cyberdeck_soundpack";

let audioCtx: AudioContext | null = null;
let noiseBuffer: AudioBuffer | null = null;
let lastClackAt = 0;

export function isSoundpackEnabled(): boolean {
  try {
    return localStorage.getItem(SOUNDPACK_KEY) === "1";
  } catch (_e) {
    return false;
  }
}

export function setSoundpackEnabled(enabled: boolean): void {
  try {
    localStorage.setItem(SOUNDPACK_KEY, enabled ? "1" : "0");
  } catch (_e) {}
  if (enabled) {
    playSound("click", true);
  }
}

export function toggleSoundpack(): boolean {
  const next = !isSoundpackEnabled();
  setSoundpackEnabled(next);
  return next;
}

function getAudioContext(): AudioContext | null {
  if (typeof window === "undefined") return null;
  const Ctx =
    window.AudioContext ||
    (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
  if (!Ctx) return null;
  if (!audioCtx) {
    try {
      audioCtx = new Ctx();
    } catch (_e) {
      return null;
    }
  }
  if (audioCtx.state === "suspended") {
    audioCtx.resume().catch(() => {});
  }
  return audioCtx;
}

function getNoiseBuffer(ctx: AudioContext): AudioBuffer {
  if (noiseBuffer && noiseBuffer.sampleRate === ctx.sampleRate) {
    return noiseBuffer;
  }
  const len = Math.max(256, Math.floor(ctx.sampleRate * 0.03));
  const buf = ctx.createBuffer(1, len, ctx.sampleRate);
  const data = buf.getChannelData(0);
  for (let i = 0; i < len; i++) {
    data[i] = (Math.random() * 2 - 1) * Math.exp(-i / (len * 0.28));
  }
  noiseBuffer = buf;
  return buf;
}

export function playSound(kind: SoundKind = "click", force = false): void {
  if (!force && !isSoundpackEnabled()) return;
  if (document.documentElement.getAttribute("data-theme") === "eink") return;
  const ctx = getAudioContext();
  if (!ctx) return;

  const now = ctx.currentTime;
  try {
    if (kind === "tick") {
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = "triangle";
      osc.frequency.setValueAtTime(2200, now);
      osc.frequency.exponentialRampToValueAtTime(900, now + 0.012);
      gain.gain.setValueAtTime(0.055, now);
      gain.gain.exponentialRampToValueAtTime(0.0001, now + 0.014);
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start(now);
      osc.stop(now + 0.016);
      return;
    }

    if (kind === "clack") {
      const perfNow = performance.now();
      if (perfNow - lastClackAt < 45) return;
      lastClackAt = perfNow;

      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = "square";
      osc.frequency.setValueAtTime(680, now);
      osc.frequency.exponentialRampToValueAtTime(240, now + 0.022);
      gain.gain.setValueAtTime(0.032, now);
      gain.gain.exponentialRampToValueAtTime(0.0001, now + 0.024);
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start(now);
      osc.stop(now + 0.026);
      return;
    }

    if (kind === "arm") {
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = "triangle";
      osc.frequency.setValueAtTime(660, now);
      osc.frequency.setValueAtTime(990, now + 0.045);
      gain.gain.setValueAtTime(0.07, now);
      gain.gain.exponentialRampToValueAtTime(0.0001, now + 0.11);
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start(now);
      osc.stop(now + 0.12);
      return;
    }

    if (kind === "alert") {
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.type = "sawtooth";
      osc.frequency.setValueAtTime(440, now);
      osc.frequency.setValueAtTime(310, now + 0.06);
      gain.gain.setValueAtTime(0.045, now);
      gain.gain.exponentialRampToValueAtTime(0.0001, now + 0.14);
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start(now);
      osc.stop(now + 0.15);
      return;
    }

    // Default mechanical switch click: filtered burst + crisp thock.
    const src = ctx.createBufferSource();
    src.buffer = getNoiseBuffer(ctx);
    const filter = ctx.createBiquadFilter();
    filter.type = "bandpass";
    filter.frequency.setValueAtTime(1900, now);
    filter.Q.setValueAtTime(1.8, now);
    const nGain = ctx.createGain();
    nGain.gain.setValueAtTime(0.085, now);
    nGain.gain.exponentialRampToValueAtTime(0.0001, now + 0.022);
    src.connect(filter);
    filter.connect(nGain);
    nGain.connect(ctx.destination);
    src.start(now);

    const osc = ctx.createOscillator();
    const oGain = ctx.createGain();
    osc.type = "sine";
    osc.frequency.setValueAtTime(340, now);
    osc.frequency.exponentialRampToValueAtTime(110, now + 0.018);
    oGain.gain.setValueAtTime(0.06, now);
    oGain.gain.exponentialRampToValueAtTime(0.0001, now + 0.02);
    osc.connect(oGain);
    oGain.connect(ctx.destination);
    osc.start(now);
    osc.stop(now + 0.022);
  } catch (_e) {}
}
