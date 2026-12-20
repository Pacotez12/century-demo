import fs from 'node:fs';
import zlib from 'node:zlib';

const PNG_SIG = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]);

const CRC_TABLE = (() => {
  const t = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
    t[n] = c >>> 0;
  }
  return t;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i++) c = CRC_TABLE[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

function makeChunk(type, data) {
  const typeBuf = Buffer.from(type, 'ascii');
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length, 0);
  const crcBuf = Buffer.alloc(4);
  crcBuf.writeUInt32BE(crc32(Buffer.concat([typeBuf, data])), 0);
  return Buffer.concat([len, typeBuf, data, crcBuf]);
}

function paeth(a, b, c) {
  const p = a + b - c;
  const pa = Math.abs(p - a);
  const pb = Math.abs(p - b);
  const pc = Math.abs(p - c);
  if (pa <= pb && pa <= pc) return a;
  if (pb <= pc) return b;
  return c;
}

export function decodePNG(buffer) {
  if (!buffer.subarray(0, 8).equals(PNG_SIG)) throw new Error('Invalid PNG signature');
  let offset = 8;
  let width = 0;
  let height = 0;
  let colorType = 0;
  const idatChunks = [];
  while (offset < buffer.length) {
    const length = buffer.readUInt32BE(offset);
    const type = buffer.subarray(offset + 4, offset + 8).toString('ascii');
    const data = buffer.subarray(offset + 8, offset + 8 + length);
    offset += 12 + length;
    if (type === 'IHDR') {
      width = data.readUInt32BE(0);
      height = data.readUInt32BE(4);
      const bitDepth = data[8];
      colorType = data[9];
      if (bitDepth !== 8 || (colorType !== 2 && colorType !== 6)) {
        throw new Error(`Unsupported PNG format: bitDepth=${bitDepth} colorType=${colorType}`);
      }
    } else if (type === 'IDAT') {
      idatChunks.push(data);
    } else if (type === 'IEND') {
      break;
    }
  }
  const bpp = colorType === 6 ? 4 : 3;
  const stride = width * bpp;
  const raw = zlib.inflateSync(Buffer.concat(idatChunks));
  const rgba = new Uint8Array(width * height * 4);
  const prevRow = new Uint8Array(stride);
  const curRow = new Uint8Array(stride);

  for (let y = 0; y < height; y++) {
    const rowStart = y * (stride + 1);
    const filter = raw[rowStart];
    for (let x = 0; x < stride; x++) {
      const v = raw[rowStart + 1 + x];
      const left = x >= bpp ? curRow[x - bpp] : 0;
      const up = prevRow[x];
      const upLeft = x >= bpp ? prevRow[x - bpp] : 0;
      let out = v;
      if (filter === 1) out = (v + left) & 0xff;
      else if (filter === 2) out = (v + up) & 0xff;
      else if (filter === 3) out = (v + ((left + up) >> 1)) & 0xff;
      else if (filter === 4) out = (v + paeth(left, up, upLeft)) & 0xff;
      curRow[x] = out;
    }
    prevRow.set(curRow);
    for (let x = 0; x < width; x++) {
      const di = (y * width + x) * 4;
      const si = x * bpp;
      rgba[di] = curRow[si];
      rgba[di + 1] = curRow[si + 1];
      rgba[di + 2] = curRow[si + 2];
      rgba[di + 3] = bpp === 4 ? curRow[si + 3] : 255;
    }
  }
  return { width, height, data: rgba };
}

export function encodePNG(width, height, rgba) {
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 6; // RGBA
  const raw = Buffer.alloc(height * (width * 4 + 1));
  for (let y = 0; y < height; y++) {
    const dst = y * (width * 4 + 1);
    raw[dst] = 0; // filter None
    Buffer.from(rgba.buffer, rgba.byteOffset + y * width * 4, width * 4).copy(raw, dst + 1);
  }
  const idat = zlib.deflateSync(raw);
  return Buffer.concat([PNG_SIG, makeChunk('IHDR', ihdr), makeChunk('IDAT', idat), makeChunk('IEND', Buffer.alloc(0))]);
}

export function comparePNGFiles(refPath, curPath, diffPath, { masks = [], tolerance = 8 } = {}) {
  const ref = decodePNG(fs.readFileSync(refPath));
  const cur = decodePNG(fs.readFileSync(curPath));
  const w = Math.max(ref.width, cur.width);
  const h = Math.max(ref.height, cur.height);
  if (ref.width !== cur.width || ref.height !== cur.height) {
    return { diffPct: 100, sizeMismatch: true, refSize: [ref.width, ref.height], curSize: [cur.width, cur.height] };
  }
  const isMasked = (x, y) => masks.some((m) => x >= m.x && x < m.x + m.w && y >= m.y && y < m.y + m.h);
  const diffImg = new Uint8Array(w * h * 4);
  let diffPixels = 0;
  let totalPixels = 0;
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const i = (y * w + x) * 4;
      if (isMasked(x, y)) {
        diffImg[i] = cur.data[i] >> 1;
        diffImg[i + 1] = cur.data[i + 1] >> 1;
        diffImg[i + 2] = cur.data[i + 2] >> 1;
        diffImg[i + 3] = 255;
        continue;
      }
      totalPixels++;
      const dr = Math.abs(ref.data[i] - cur.data[i]);
      const dg = Math.abs(ref.data[i + 1] - cur.data[i + 1]);
      const db = Math.abs(ref.data[i + 2] - cur.data[i + 2]);
      if (dr > tolerance || dg > tolerance || db > tolerance) {
        diffPixels++;
        diffImg[i] = 255;
        diffImg[i + 1] = 40;
        diffImg[i + 2] = 40;
        diffImg[i + 3] = 255;
      } else {
        diffImg[i] = cur.data[i] >> 2;
        diffImg[i + 1] = cur.data[i + 1] >> 2;
        diffImg[i + 2] = cur.data[i + 2] >> 2;
        diffImg[i + 3] = 255;
      }
    }
  }
  const diffPct = totalPixels ? (diffPixels / totalPixels) * 100 : 0;
  if (diffPct > 0.5 && diffPath) {
    fs.mkdirSync(diffPath.substring(0, diffPath.lastIndexOf('/')), { recursive: true });
    fs.writeFileSync(diffPath, encodePNG(w, h, diffImg));
  }
  return { diffPct, diffPixels, totalPixels };
}
