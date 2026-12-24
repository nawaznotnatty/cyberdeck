export const MAX_MIRROR_CHUNKS = 512;
export const MAX_MIRROR_BYTES = 4 * 1024 * 1024;

export interface MirrorChunkState {
  frameId: number;
  chunkCount: number;
  received: number;
  totalBytes: number;
  chunks: Array<Uint8Array | null>;
}

/**
 * Reassembles binary "CM" (0x43, 0x4D) 12-byte big-endian framed WebRTC DataChannel
 * mirror chunks into a complete JPEG byte array.
 */
export function assembleCMChunkBytes(
  current: MirrorChunkState | null,
  buf: ArrayBuffer
): { nextAssembly: MirrorChunkState | null; jpegBytes: Uint8Array | null } {
  if (!buf || buf.byteLength < 12) {
    return { nextAssembly: current, jpegBytes: null };
  }
  const dv = new DataView(buf);
  if (dv.getUint8(0) !== 0x43 || dv.getUint8(1) !== 0x4d) {
    return { nextAssembly: current, jpegBytes: null };
  }
  const frameId = dv.getUint32(2, false);
  const chunkIdx = dv.getUint16(6, false);
  const chunkCount = dv.getUint16(8, false);
  if (chunkCount < 1 || chunkCount > MAX_MIRROR_CHUNKS || chunkIdx >= chunkCount) {
    return { nextAssembly: null, jpegBytes: null };
  }
  const payloadLen = buf.byteLength - 12;
  if (payloadLen > MAX_MIRROR_BYTES) {
    return { nextAssembly: null, jpegBytes: null };
  }

  let asm = current;
  if (!asm || asm.frameId !== frameId || asm.chunkCount !== chunkCount) {
    const chunks: Array<Uint8Array | null> = [];
    for (let i = 0; i < chunkCount; i++) {
      chunks.push(null);
    }
    asm = {
      frameId,
      chunkCount,
      received: 0,
      totalBytes: 0,
      chunks,
    };
  }

  const payload = new Uint8Array(buf, 12);
  if (asm.chunks[chunkIdx] === null) {
    if (asm.totalBytes + payload.byteLength > MAX_MIRROR_BYTES) {
      return { nextAssembly: null, jpegBytes: null };
    }
    asm.chunks[chunkIdx] = payload;
    asm.received += 1;
    asm.totalBytes += payload.byteLength;
  }

  if (asm.received < asm.chunkCount) {
    return { nextAssembly: asm, jpegBytes: null };
  }

  const jpegBytes = new Uint8Array(asm.totalBytes);
  let offset = 0;
  for (let i = 0; i < asm.chunks.length; i++) {
    const part = asm.chunks[i];
    if (part) {
      jpegBytes.set(part, offset);
      offset += part.byteLength;
    }
  }
  return {
    nextAssembly: null,
    jpegBytes,
  };
}
