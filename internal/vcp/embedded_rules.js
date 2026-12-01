/**
 * FlashMusic Dynamic Playback Rule Engine (方案 A 客户端分布式直拉核心内核)
 * Version: 2026.11.17.3
 * License: Proprietary / FlashMusic Project (real Argus/Ladon signing adapted from tsukiyo-zero/hongguoTV / fqapp, GPL-3.0-only)
 */
(function(global) {
  const ENGINE_VERSION = '2026.11.17.3';
  function utf8Encode(str) {
    const s = String(str == null ? '' : str);
    const out = [];
    for (let i = 0; i < s.length; i++) {
      let c = s.charCodeAt(i);
      if (c < 0x80) {
        out.push(c);
      } else if (c < 0x800) {
        out.push(0xc0 | (c >> 6), 0x80 | (c & 0x3f));
      } else if (c >= 0xd800 && c <= 0xdbff && i + 1 < s.length) {
        const c2 = s.charCodeAt(++i);
        const cp = 0x10000 + (((c & 0x3ff) << 10) | (c2 & 0x3ff));
        out.push(0xf0 | (cp >> 18), 0x80 | ((cp >> 12) & 0x3f), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
      } else {
        out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f));
      }
    }
    return new Uint8Array(out);
  }
  function utf8Decode(bytes) {
    let out = '';
    for (let i = 0; i < bytes.length; ) {
      const b0 = bytes[i++];
      if (b0 < 0x80) {
        out += String.fromCharCode(b0);
      } else if ((b0 & 0xe0) === 0xc0 && i < bytes.length) {
        out += String.fromCharCode(((b0 & 0x1f) << 6) | (bytes[i++] & 0x3f));
      } else if ((b0 & 0xf0) === 0xe0 && i + 1 < bytes.length) {
        out += String.fromCharCode(((b0 & 0x0f) << 12) | ((bytes[i++] & 0x3f) << 6) | (bytes[i++] & 0x3f));
      } else if ((b0 & 0xf8) === 0xf0 && i + 2 < bytes.length) {
        const cp = (((b0 & 0x07) << 18) | ((bytes[i++] & 0x3f) << 12) | ((bytes[i++] & 0x3f) << 6) | (bytes[i++] & 0x3f)) - 0x10000;
        out += String.fromCharCode(0xd800 + (cp >> 10), 0xdc00 + (cp & 0x3ff));
      } else {
        out += String.fromCharCode(0xfffd);
      }
    }
    return out;
  }

  // --- 1. 跨平台 Polyfill (兼容 Browser / Android WebView / QuickJS 无 Node 环境) ---
  if (typeof global.Buffer === 'undefined' || !global.Buffer.prototype || !global.Buffer.prototype.writeFloatLE) {
    const B64_CHARS = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
    function encodeBase64(bytes) {
      let out = '';
      for (let i = 0; i < bytes.length; i += 3) {
        const b0 = bytes[i];
        const b1 = i + 1 < bytes.length ? bytes[i + 1] : 0;
        const b2 = i + 2 < bytes.length ? bytes[i + 2] : 0;
        out += B64_CHARS[b0 >> 2];
        out += B64_CHARS[((b0 & 3) << 4) | (b1 >> 4)];
        out += i + 1 < bytes.length ? B64_CHARS[((b1 & 15) << 2) | (b2 >> 6)] : '=';
        out += i + 2 < bytes.length ? B64_CHARS[b2 & 63] : '=';
      }
      return out;
    }
    function decodeBase64(str) {
      const clean = String(str).replace(/-/g, '+').replace(/_/g, '/').replace(/[^A-Za-z0-9+/=]/g, '');
      const len = clean.length;
      if (!len) return new Uint8Array(0);
      let pad = 0;
      if (clean.endsWith('==')) pad = 2;
      else if (clean.endsWith('=')) pad = 1;
      const outLen = Math.max(0, (len * 3) / 4 - pad);
      const out = new Uint8Array(outLen);
      let p = 0;
      for (let i = 0; i < len; i += 4) {
        const c0 = B64_CHARS.indexOf(clean[i]);
        const c1 = B64_CHARS.indexOf(clean[i + 1]);
        const c2 = B64_CHARS.indexOf(clean[i + 2]);
        const c3 = B64_CHARS.indexOf(clean[i + 3]);
        const n = (c0 << 18) | (c1 << 12) | ((c2 < 0 ? 0 : c2) << 6) | (c3 < 0 ? 0 : c3);
        if (p < outLen) out[p++] = (n >> 16) & 255;
        if (p < outLen && c2 >= 0) out[p++] = (n >> 8) & 255;
        if (p < outLen && c3 >= 0) out[p++] = n & 255;
      }
      return out;
    }

    function BufferShim(arg, enc) {
      if (typeof arg === 'number') {
        const u = new Uint8Array(arg);
        Object.setPrototypeOf(u, BufferShim.prototype);
        return u;
      }
      if (Array.isArray(arg) || arg instanceof Uint8Array) {
        const u = new Uint8Array(arg);
        Object.setPrototypeOf(u, BufferShim.prototype);
        return u;
      }
      if (typeof arg === 'string') {
        if (enc === 'hex') {
          const clean = arg.trim();
          const u = new Uint8Array(clean.length / 2);
          for (let i = 0; i < clean.length; i += 2) u[i / 2] = parseInt(clean.substring(i, i + 2), 16);
          Object.setPrototypeOf(u, BufferShim.prototype);
          return u;
        }
        if (enc === 'ascii') {
          const u = new Uint8Array(arg.length);
          for (let i = 0; i < arg.length; i++) u[i] = arg.charCodeAt(i) & 255;
          Object.setPrototypeOf(u, BufferShim.prototype);
          return u;
        }
        if (enc === 'base64' || enc === 'base64url') {
          const u = decodeBase64(arg);
          Object.setPrototypeOf(u, BufferShim.prototype);
          return u;
        }
        const u = utf8Encode(arg);
        Object.setPrototypeOf(u, BufferShim.prototype);
        return u;
      }
      const u = new Uint8Array(0);
      Object.setPrototypeOf(u, BufferShim.prototype);
      return u;
    }
    BufferShim.prototype = Object.create(Uint8Array.prototype);
    BufferShim.alloc = function(size, fill = 0) {
      const u = new Uint8Array(size);
      if (fill) u.fill(fill);
      Object.setPrototypeOf(u, BufferShim.prototype);
      return u;
    };
    BufferShim.from = function(arg, enc) { return BufferShim(arg, enc); };
    BufferShim.isBuffer = function(b) { return b instanceof BufferShim || b instanceof Uint8Array; };
    BufferShim.concat = function(list) {
      let len = 0;
      for (const b of list) len += b.length;
      const out = BufferShim.alloc(len);
      let off = 0;
      for (const b of list) { out.set(b, off); off += b.length; }
      return out;
    };
    BufferShim.prototype.writeUInt32LE = function(val, off = 0) {
      new DataView(this.buffer, this.byteOffset, this.byteLength).setUint32(off, val >>> 0, true);
    };
    BufferShim.prototype.writeUInt32BE = function(val, off = 0) {
      new DataView(this.buffer, this.byteOffset, this.byteLength).setUint32(off, val >>> 0, false);
    };
    BufferShim.prototype.writeFloatLE = function(val, off = 0) {
      new DataView(this.buffer, this.byteOffset, this.byteLength).setFloat32(off, Number(val), true);
    };
    BufferShim.prototype.readUInt32LE = function(off = 0) {
      return new DataView(this.buffer, this.byteOffset, this.byteLength).getUint32(off, true);
    };
    BufferShim.prototype.readUInt32BE = function(off = 0) {
      return new DataView(this.buffer, this.byteOffset, this.byteLength).getUint32(off, false);
    };
    BufferShim.prototype.writeBigUInt64BE = function(val, off = 0) {
      new DataView(this.buffer, this.byteOffset, this.byteLength).setBigUint64(off, BigInt(val), false);
    };
    BufferShim.prototype.writeBigUInt64LE = function(val, off = 0) {
      new DataView(this.buffer, this.byteOffset, this.byteLength).setBigUint64(off, BigInt(val), true);
    };
    BufferShim.prototype.readBigUInt64LE = function(off = 0) {
      return new DataView(this.buffer, this.byteOffset, this.byteLength).getBigUint64(off, true);
    };
    BufferShim.prototype.copy = function(target, targetStart = 0, sourceStart = 0, sourceEnd = this.length) {
      target.set(this.subarray(sourceStart, sourceEnd), targetStart);
    };
    BufferShim.prototype.reverse = function() {
      Uint8Array.prototype.reverse.call(this);
      return this;
    };
    BufferShim.prototype.toString = function(enc = 'utf8') {
      if (enc === 'hex') {
        let h = '';
        for (let i = 0; i < this.length; i++) h += this[i].toString(16).padStart(2, '0');
        return h;
      }
      if (enc === 'ascii') {
        let s = '';
        for (let i = 0; i < this.length; i++) s += String.fromCharCode(this[i]);
        return s;
      }
      if (enc === 'base64') {
        return encodeBase64(this);
      }
      if (enc === 'base64url') {
        return encodeBase64(this).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '');
      }
      return utf8Decode(this);
    };
    BufferShim.prototype.subarray = function(start, end) {
      const sub = Uint8Array.prototype.subarray.call(this, start, end);
      Object.setPrototypeOf(sub, BufferShim.prototype);
      return sub;
    };
    global.Buffer = BufferShim;
  }

  // --- 2. 纯 JS MD5 (Byte-exact UTF-8 & Uint8Array compatible) ---
  function pureJsMd5(input) {
    function safeAdd(x, y) { const lsw = (x & 0xffff) + (y & 0xffff); const msw = (x >> 16) + (y >> 16) + (lsw >> 16); return (msw << 16) | (lsw & 0xffff); }
    function bitRol(num, cnt) { return (num << cnt) | (num >>> (32 - cnt)); }
    function md5cmn(q, a, b, x, s, t) { return safeAdd(bitRol(safeAdd(safeAdd(a, q), safeAdd(x, t)), s), b); }
    function md5ff(a, b, c, d, x, s, t) { return md5cmn((b & c) | (~b & d), a, b, x, s, t); }
    function md5gg(a, b, c, d, x, s, t) { return md5cmn((b & d) | (c & ~d), a, b, x, s, t); }
    function md5hh(a, b, c, d, x, s, t) { return md5cmn(b ^ c ^ d, a, b, x, s, t); }
    function md5ii(a, b, c, d, x, s, t) { return md5cmn(c ^ (b | ~d), a, b, x, s, t); }
    function binlMD5(x, len) {
      x[len >> 5] |= 0x80 << (len % 32);
      x[(((len + 64) >>> 9) << 4) + 14] = len;
      let a = 1732584193, b = -271733879, c = -1732584194, d = 271733878;
      for (let i = 0; i < x.length; i += 16) {
        const olda = a, oldb = b, oldc = c, oldd = d;
        a = md5ff(a, b, c, d, x[i], 7, -680876936); d = md5ff(d, a, b, c, x[i + 1], 12, -389564586);
        c = md5ff(c, d, a, b, x[i + 2], 17, 606105819); b = md5ff(b, c, d, a, x[i + 3], 22, -1044525330);
        a = md5ff(a, b, c, d, x[i + 4], 7, -176418897); d = md5ff(d, a, b, c, x[i + 5], 12, 1200080426);
        c = md5ff(c, d, a, b, x[i + 6], 17, -1473231341); b = md5ff(b, c, d, a, x[i + 7], 22, -45705983);
        a = md5ff(a, b, c, d, x[i + 8], 7, 1770035416); d = md5ff(d, a, b, c, x[i + 9], 12, -1958414417);
        c = md5ff(c, d, a, b, x[i + 10], 17, -42063); b = md5ff(b, c, d, a, x[i + 11], 22, -1990404162);
        a = md5ff(a, b, c, d, x[i + 12], 7, 1804603682); d = md5ff(d, a, b, c, x[i + 13], 12, -40341101);
        c = md5ff(c, d, a, b, x[i + 14], 17, -1502002290); b = md5ff(b, c, d, a, x[i + 15], 22, 1236535329);
        a = md5gg(a, b, c, d, x[i + 1], 5, -165796510); d = md5gg(d, a, b, c, x[i + 6], 9, -1069501632);
        c = md5gg(c, d, a, b, x[i + 11], 14, 643717713); b = md5gg(b, c, d, a, x[i], 20, -373897302);
        a = md5gg(a, b, c, d, x[i + 5], 5, -701558691); d = md5gg(d, a, b, c, x[i + 10], 9, 38016083);
        c = md5gg(c, d, a, b, x[i + 15], 14, -660478335); b = md5gg(b, c, d, a, x[i + 4], 20, -405537848);
        a = md5gg(a, b, c, d, x[i + 9], 5, 568446438); d = md5gg(d, a, b, c, x[i + 14], 9, -1019803690);
        c = md5gg(c, d, a, b, x[i + 3], 14, -187363961); b = md5gg(b, c, d, a, x[i + 8], 20, 1163531501);
        a = md5gg(a, b, c, d, x[i + 13], 5, -1444681467); d = md5gg(d, a, b, c, x[i + 2], 9, -51403784);
        c = md5gg(c, d, a, b, x[i + 7], 14, 1735328473); b = md5gg(b, c, d, a, x[i + 12], 20, -1926607734);
        a = md5hh(a, b, c, d, x[i + 5], 4, -378558); d = md5hh(d, a, b, c, x[i + 8], 11, -2022574463);
        c = md5hh(c, d, a, b, x[i + 11], 16, 1839030562); b = md5hh(b, c, d, a, x[i + 14], 23, -35309556);
        a = md5hh(a, b, c, d, x[i + 1], 4, -1530992060); d = md5hh(d, a, b, c, x[i + 4], 11, 1272893353);
        c = md5hh(c, d, a, b, x[i + 7], 16, -155497632); b = md5hh(b, c, d, a, x[i + 10], 23, -1094730640);
        a = md5hh(a, b, c, d, x[i + 13], 4, 681279174); d = md5hh(d, a, b, c, x[i], 11, -358537222);
        c = md5hh(c, d, a, b, x[i + 3], 16, -722521979); b = md5hh(b, c, d, a, x[i + 6], 23, 76029189);
        a = md5hh(a, b, c, d, x[i + 9], 4, -640364487); d = md5hh(d, a, b, c, x[i + 12], 11, -421815835);
        c = md5hh(c, d, a, b, x[i + 15], 16, 530742520); b = md5hh(b, c, d, a, x[i + 2], 23, -995338651);
        a = md5ii(a, b, c, d, x[i], 6, -198630844); d = md5ii(d, a, b, c, x[i + 7], 10, 1126891415);
        c = md5ii(c, d, a, b, x[i + 14], 15, -1416354905); b = md5ii(b, c, d, a, x[i + 5], 21, -57434055);
        a = md5ii(a, b, c, d, x[i + 12], 6, 1700485571); d = md5ii(d, a, b, c, x[i + 3], 10, -1894986606);
        c = md5ii(c, d, a, b, x[i + 10], 15, -1051523); b = md5ii(b, c, d, a, x[i + 1], 21, -2054922799);
        a = md5ii(a, b, c, d, x[i + 8], 6, 1873313359); d = md5ii(d, a, b, c, x[i + 15], 10, -30611744);
        c = md5ii(c, d, a, b, x[i + 6], 15, -1560198380); b = md5ii(b, c, d, a, x[i + 13], 21, 1309151649);
        a = md5ii(a, b, c, d, x[i + 4], 6, -145523070); d = md5ii(d, a, b, c, x[i + 11], 10, -1120210379);
        c = md5ii(c, d, a, b, x[i + 2], 15, 718787259); b = md5ii(b, c, d, a, x[i + 9], 21, -343485551);
        a = safeAdd(a, olda); b = safeAdd(b, oldb); c = safeAdd(c, oldc); d = safeAdd(d, oldd);
      }
      return [a, b, c, d];
    }
    const bytes = (input instanceof Uint8Array || (global.Buffer && global.Buffer.isBuffer(input)))
      ? input
      : utf8Encode(String(input == null ? '' : input));
    const bin = [];
    for (let i = 0; i < bytes.length * 8; i += 8) bin[i >> 5] |= (bytes[i / 8] & 255) << (i % 32);
    const words = binlMD5(bin, bytes.length * 8);
    let hex = '';
    for (let i = 0; i < 16; i++) hex += ((words[i >> 2] >> ((i % 4) * 8)) & 255).toString(16).padStart(2, '0');
    return hex;
  }

  function md5DigestBuffer(input) { return global.Buffer.from(pureJsMd5(input), 'hex'); }
  function md5Hex(input) { return pureJsMd5(input).toUpperCase(); }

  // --- 3. 纯 JS SM3 散列算法 ---
  function sm3(input) {
    const source = global.Buffer.isBuffer(input) ? input : global.Buffer.from(input);
    const data = global.Buffer.alloc(Math.ceil((source.length + 9) / 64) * 64);
    source.copy(data);
    data[source.length] = 0x80;
    data.writeBigUInt64BE(BigInt(source.length) * 8n, data.length - 8);
    const state = new Uint32Array([0x7380166f, 0x4914b2b9, 0x172442d7, 0xda8a0600, 0xa96f30bc, 0x163138aa, 0xe38dee4d, 0xb0fb0e4e]);
    const words = new Uint32Array(68);
    const rotate = (x, n) => ((x << (n & 31)) | (x >>> ((32 - n) & 31))) >>> 0;
    for (let offset = 0; offset < data.length; offset += 64) {
      for (let i = 0; i < 16; i++) words[i] = data.readUInt32BE(offset + i * 4);
      for (let i = 16; i < 68; i++) {
        const x = words[i - 16] ^ words[i - 9] ^ rotate(words[i - 3], 15);
        words[i] = x ^ rotate(x, 15) ^ rotate(x, 23) ^ rotate(words[i - 13], 7) ^ words[i - 6];
      }
      let [a, b, c, d, e, f, g, h] = state;
      for (let i = 0; i < 64; i++) {
        const a12 = rotate(a, 12);
        const s1 = rotate((a12 + e + rotate(i < 16 ? 0x79cc4519 : 0x7a879d8a, i)) >>> 0, 7);
        const s2 = s1 ^ a12;
        const ff = i < 16 ? a ^ b ^ c : (a & b) | (a & c) | (b & c);
        const gg = i < 16 ? e ^ f ^ g : (e & f) | (~e & g);
        const t1 = (ff + d + s2 + (words[i] ^ words[i + 4])) >>> 0;
        const t2 = (gg + h + s1 + words[i]) >>> 0;
        d = c; c = rotate(b, 9); b = a; a = t1;
        h = g; g = rotate(f, 19); f = e;
        e = (t2 ^ rotate(t2, 9) ^ rotate(t2, 17)) >>> 0;
      }
      const next = [a, b, c, d, e, f, g, h];
      for (let i = 0; i < 8; i++) state[i] ^= next[i];
    }
    const digest = global.Buffer.alloc(32);
    for (let i = 0; i < 8; i++) digest.writeUInt32BE(state[i], i * 4);
    return digest;
  }

  // --- 4. 字节官方原生签名组件（与 hk-app-source 字节级等价）---
  const PROCESS_NONCE = (function() {
    const arr = new Uint8Array(18);
    for (let i = 0; i < 18; i++) arr[i] = Math.floor(Math.random() * 256);
    return global.Buffer.from(arr).toString('base64url');
  })();
  const PROCESS_STARTED = Date.now();
  const VIDEO_API = 'https://api5-normal-sinfonlinea.fqnovel.com/novel/player/multi_video_model/v1/';
  const VIDEO_TAB_API = 'https://api5-normal-sinfonlinea.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v1/';
  const PLAYBACK_UA = 'com.phoenix.read/71532 (Linux; U; Android 9; SM-N9860; Build/PQ3A.190705.10241111;tt-ok/3.12.13.20)';
  const DEVICE_BASE = {
    ac: 'wifi', channel: 'update_64', aid: '8662', app_name: 'novelread',
    version_code: '71332', version_name: '7.1.3.32', device_platform: 'android', os: 'android',
    ssmix: 'a', device_type: '25053RT47C', device_brand: 'Redmi', language: 'zh', os_api: '36',
    os_version: '16', manifest_version_code: '71332', resolution: '1280*2772', dpi: '520',
    update_version_code: '71332', host_abi: 'arm64-v8a', dragon_device_type: 'phone', pv_player: '71332',
    compliance_status: '0', need_personal_recommend: '1', player_so_load: '1', is_android_pad_screen: '0',
  };

  function u32(v) { return Number(v) >>> 0; }
  function rol32(v, c) { const n = c & 31, x = u32(v); return u32((x << n) | (x >>> (32 - n))); }
  function ror32(v, c) { const n = c & 31, x = u32(v); return u32((x >>> n) | (x << (32 - n))); }
  function ror64(v, c) { const n = BigInt(c) & 63n, x = BigInt.asUintN(64, BigInt(v)); return BigInt.asUintN(64, (x >> n) | (x << (64n - n))); }
  function le32(v) { const b = global.Buffer.alloc(4); b.writeUInt32LE(u32(v)); return b; }
  function be32(v) { const b = global.Buffer.alloc(4); b.writeUInt32BE(u32(v)); return b; }
  function zigzag(v) { const n = BigInt(v); return n < 0n ? ((-n) * 2n - 1n) : n * 2n; }
  function varint(v) { let n = BigInt(v); const out = []; while (n > 127n) { out.push(Number((n & 127n) | 128n)); n >>= 7n; } out.push(Number(n)); return global.Buffer.from(out); }
  function protoField(tag, value, type = 'string') {
    if (value === undefined || value === null || value === '') return global.Buffer.alloc(0);
    if (type === 'bytes' || type === 'string' || type === 'message') {
      const body = type === 'bytes' ? global.Buffer.from(value) : type === 'message' ? value : global.Buffer.from(String(value));
      return global.Buffer.concat([varint((BigInt(tag) << 3n) | 2n), varint(body.length), body]);
    }
    if (type === 'float') { const body = global.Buffer.alloc(4); body.writeFloatLE(Number(value)); return global.Buffer.concat([varint((BigInt(tag) << 3n) | 5n), body]); }
    return global.Buffer.concat([varint(BigInt(tag) << 3n), varint(type === 'sint' ? zigzag(value) : value)]);
  }
  function proto(fields) { return global.Buffer.concat(fields.map(([tag, value, type]) => protoField(tag, value, type))); }
  function getIv(iv, data) { let value = u32(iv); for (let i = 0; i < data.length; i += 1) { if ((i & 1) === 0) value = u32((value >>> 4) ^ value ^ (value << 6) ^ data[i]); else value = u32(~((value >>> 7) ^ value ^ (data[i] | (value << 12)))); } return value; }
  function sumMd5(data) { let check = 0x20220420; for (let i = 0; i < 12; i += 1) { const temp = (i & 1) === 0 ? (check >>> 3) ^ check : (check >>> 5) ^ check; check = (i & 1) === 0 ? data[i] ^ (check << 7) : data[i] | (check << 11); if ((i & 1) !== 0) check = ~check; check = u32(check ^ temp); } return u32((check | 4) ^ 0x1000000); }

  const BRANCH2_SV = [0xa7aefe20,0x7149f1d6,0x47e4ca07,0xe9b58f67,0x93b924de,0xc614d0f5,0x38afe0ef,0xb2bbad73,0xe24444c3,0x9d3aec9b,0xdf7b37e4,0xd8b16d40,0xf8ac31b8,0x76b9a90b,0x31d833ee,0x953fce64,0x353595a4,0x4609c13b,0x36925008,0x8c6d0925,0x5df5c177,0x1cfbf52b,0x8a4fa7f0,0x114ca35e,0x8193f984,0x7a7a8733,0x316ab4d5,0x3c20cfc9,0xa6d84453,0x3a18500c,0x798ec47a,0x97a76b28,0x66c4ff96,0x51716443,0xdd2fc3b,0xb5696da7,0xbbeb3ac5,0x5c53d204,0xd32608ce,0x7279b9ec,0xf4188ecf,0xf7d793db,0x332cc491,0xab76ae15,0x9bebe727,0x18a01384,0x5be9f8a7,0x5f90a754,0x39b663c0,0x36673c83,0x7c92f514,0x9d7d94d7,0xe2e8d9aa,0x5f7e9ea9,0x7abd4551,0x569e05da,0x40a25632,0x3df5a9a5,0xbab37d80,0x454286dc,0x3f5d4e78,0x3d7b75d,0xb1fe4af7,0xa5ab26a3];
  const BRANCH2_ORDERS = global.Buffer.from('0f0704000908030a060b050d0e010c020f05080c0009020103070e060b0a0d04060500070c000a04080f010b0d09020e060b02050403080101070a000d0c090e0d070e0f0b0208030c0509010004060a0d0902060f0b0a040807000c0503010e0c090f07060f030e020d0405010b0a000c050a090e0802040407030f01060b000b0f0408020a0700090d06010e03050c0b060a0508020c03070f0e090d0001040906080f050800040a0b030d01020c0e090d0c0604070a03030f00080105020e01000d0f090a0b0e0402080703060c0501080a0c0f0905060b000304020e070d04080f000c0f0e0d0a01060207090503040205080d0b0a0606000e0f070c09030a08040f000b01060d0c0709030e05020a070b050f00020e0108030d0c0609040d070f08050f06040b0a0e0c090002030d0c020704010b0e0e08060f09050003','hex');

  function md5V3Step(kind, a, b, c, d, m, shift, constant) {
    let f; if (kind === 0) f = (b & c) | ((~b) & d); else if (kind === 1) f = (b & d) | (c & (~d)); else if (kind === 2) f = b ^ c ^ d; else f = c ^ (b | (~d));
    return u32(b + rol32(u32(a + f + m + constant), shift));
  }
  function md5SumV3(message, countV2, orders, countV1) {
    const sv = BRANCH2_SV.map((v) => ror32(v, countV1));
    const start = [ror32(0x79e0f2fb, countV2), ror32(0xc8b52570, countV2), ror32(0xebc2f8cd, countV2), ror32(0x7c104d93, countV2)];
    const endCount = (countV2 + 6) & 255;
    const end = [ror32(0x19be4866, endCount), ror32(0xe85986b4, endCount), ror32(0xe19b326e, endCount), ror32(0x71d1d7d4, endCount)];
    const m = []; for (let i = 0; i < 16; i += 1) m.push(message.readUInt32LE(i * 4));
    let [a,b,c,d] = start;
    const run = (kind, ord, shifts, offset) => {
      for (let i = 0; i < 16; i += 1) {
        const phase = i & 3;
        const next = phase === 0 ? md5V3Step(kind,a,b,c,d,m[ord[offset+i]],shifts[i],sv[offset+i]) : phase === 1 ? md5V3Step(kind,d,a,b,c,m[ord[offset+i]],shifts[i],sv[offset+i]) : phase === 2 ? md5V3Step(kind,c,d,a,b,m[ord[offset+i]],shifts[i],sv[offset+i]) : md5V3Step(kind,b,c,d,a,m[ord[offset+i]],shifts[i],sv[offset+i]);
        if (phase === 0) a = next; else if (phase === 1) d = next; else if (phase === 2) c = next; else b = next;
      }
    };
    run(0, orders, [7,12,17,22,7,12,17,22,7,12,17,22,7,12,17,22], 0);
    run(1, orders, [5,9,14,20,5,9,14,20,5,9,14,20,5,9,14,20], 16);
    run(2, orders, [4,11,16,23,4,11,16,23,4,11,16,23,4,11,16,23], 32);
    run(3, orders, [6,10,15,21,6,10,15,21,6,10,15,21,6,10,15,21], 48);
    const ret = global.Buffer.alloc(16);
    ret.writeUInt32LE(u32((start[0] + a) ^ end[0]), 0); ret.writeUInt32LE(u32((start[1] + b) ^ end[1]), 4);
    ret.writeUInt32LE(u32((start[2] + c) ^ end[2]), 8); ret.writeUInt32LE(u32((start[3] + d) ^ end[3]), 12);
    return global.Buffer.concat([ret, le32(sumMd5(ret))]);
  }
  function branch2F13(iv, querySm3, bodyMd5, tsBytes, khronos) {
    const v = (iv & 13) * 86; const ivV0 = ((v >>> 15) & 255) + ((v >>> 8) & 255);
    const n1 = [0x8980f29b,0xeb549c7f,0xb08726db,0xd40cb5e6,0xe8f559e4][ivV0];
    const countV1 = (n1 + khronos + 1) & 255; const countV2 = u32(n1 + khronos);
    const shift = (countV2 + 5) & 7; const seed = [0x84,0x96,0x77,0x9d,0xd4,0x15,0x0b,0xf8];
    const pad = global.Buffer.from(seed.map((val) => ((val | (val << 8)) >> shift) & 255));
    const input = global.Buffer.concat([querySm3,bodyMd5,tsBytes,pad,global.Buffer.from('a0010000','hex')]);
    return md5SumV3(input,countV2,BRANCH2_ORDERS.subarray(ivV0 << 6,(ivV0 + 1) << 6),countV1);
  }
  function bxor(a, b) { const out = global.Buffer.alloc(Math.min(a.length, b.length)); for (let i = 0; i < out.length; i += 1) out[i] = a[i] ^ b[i]; return out; }
  function hashF13(querySm3, bodyMd5, tsBytes, khronos) {
    const iv = getIv(getIv(getIv(0x20230928, querySm3), bodyMd5), tsBytes); const low = iv & 15; const ivV0 = (low * 171) >> 9; const branch = low - ivV0 * 3;
    if (branch === 2) return branch2F13(iv, querySm3, bodyMd5, tsBytes, khronos);
    if (branch !== 0) return global.Buffer.concat([querySm3.subarray(0, 16), bodyMd5, le32(sumMd5(global.Buffer.concat([querySm3, bodyMd5])))]);
    const ivV1List = [0xc4a78580, 0xb3c0fd39, 0xc58c5686, 0xc9aa3ba7, 0xf5a7adf2, 0x963c2ed1];
    const ivV1 = ivV1List[ivV0]; const countV1 = (ivV1 + khronos + 1) & 255; const countV2 = u32(ivV1 + khronos);
    const tt02 = [0xebb64faf,0x7aadcc2,0xcf3187bf,0xe01138ff,0x6d0bfcff,0x5a30a3be,0xb41ad638,0x34180eb8,0xf233eb6f,0xb1a584cc,0xccc30dc7,0x47d1db51,0xd55653de,0x70a84fa1,0x57473c12,0xf76f0288,0x2c077f0a,0xda0dcad0,0xfbb86f6c,0xfdc4cf00,0x688a020d,0xe676c6a6,0x8cd6338b,0x1a3c8d0e,0xcce8b06b,0x6ad0ed0b,0xa0522717,0xdc71ac83,0x2285db71,0xd5b4dda6,0x736f8650,0x6560306c,0x617ce2a6,0xe423417e,0xa40e143,0x544e4032,0x88dffb2a,0x716c1ae0,0x4c467a88,0x5b23bb3,0xe1d0b866,0xbaa3dcb8,0xae3374d3,0xc3381a50,0x1702f75b,0xfe6da368,0xf0b4cf48,0x4e0ffbb8,0x72aad10d,0x26c53a3d,0xf2bce0f6,0xb4557581,0x4a257fdd,0x8c3182a2,0xab0b3b86,0x3d5dfb14,0x4f103634,0xd37b52d7,0x444eff16,0xeb0a33d1,0x6ca86f6e,0x284ba7,0x8387cfa,0x5fb37586];
    const tt = tt02.map((v) => ror32(v, countV1)); const n0 = (countV2 + 2) & 7; const seed = [0xfa,0x45,0x61,0xd7];
    const pad = global.Buffer.from(seed.map((v) => ((v | (v << 8)) >> n0) & 255));
    const data = global.Buffer.concat([querySm3, bodyMd5, tsBytes, pad, global.Buffer.from('00000000000001a0','hex')]);
    const di = []; for (let i = 0; i < data.length; i += 4) di.push(data.readUInt32BE(i));
    let di0 = di[0];
    for (let i = 0; i < 112; i += 1) {
      const di1 = di[i + 1], di14 = di[i + 14];
      const r1 = rol32(di1, 14) ^ rol32(di1, 25) ^ (di1 >>> 3);
      const r2 = rol32(di14, 13) ^ rol32(di14, 15) ^ (di14 >>> 10);
      di.push(u32(di0 + di[i + 9] + r1 + r2)); di0 = di1;
    }
    const init = [0x7aba4fc8,0x67166507,0x6403fa00,0x340f512f,984304912,3005047866,2874125293,2152413264].map((v) => ror32(v, countV2 & 31));
    const chosen = [[101,5,7,6,3,2,1,0,5,4,3],[96,0,6,7,5,3,2,1,5,4,4],[96,7,6,2,1,4,0,5,4,3,5],[99,3,6,2,4,5,1,0,0,7,6],[96,0,5,6,7,3,1,2,5,4,4],[100,2,0,3,5,4,6,7,2,1,5]][ivV0];
    let d = init.slice();
    for (let i = 0; i < chosen[0]; i += 1) {
      const base = ivV1 + i; const n0v = di[base & 127];
      const n1 = ((d[chosen[3]] ^ d[chosen[4]]) & d[chosen[1]]) ^ d[chosen[3]];
      const n2 = rol32(d[chosen[1]],26)^rol32(d[chosen[1]],21)^rol32(d[chosen[1]],7);
      const n4 = u32(n0v+n1+n2+tt[base&63]+d[chosen[5]]);
      const n5 = rol32(d[chosen[2]],30)^rol32(d[chosen[2]],19)^rol32(d[chosen[2]],10);
      const n6 = (d[chosen[2]]&d[chosen[6]])|((d[chosen[2]]|d[chosen[6]])&d[chosen[7]]);
      const n7 = u32(n5+n6); const old = d[chosen[9]]; d.unshift(d.pop());
      d[chosen[10]] = u32(n7+n4); d[chosen[8]] = u32(old+n4);
    }
    const ret = global.Buffer.alloc(32); for (let i = 0; i < 8; i += 1) ret.writeUInt32BE(u32(d[i]+init[i]), i*4);
    const folded = bxor(ret.subarray(0,16), ret.subarray(16)); folded.copy(ret,0);
    return global.Buffer.concat([ret.subarray(0,16), le32(sumMd5(ret.subarray(0,16)))]);
  }

  function reverseBits(value) { let result = 0; for (let i = 0; i < 8; i += 1) result = (result << 1) | ((value >> i) & 1); return result; }
  function rc4Gorgon(data, key) {
    const s = Array.from({ length: 256 }, (_v, i) => i); let j = 0;
    for (let i = 0; i < 256; i += 1) { j = (j + s[i] + key[i % key.length]) & 255; s[i] = s[j]; }
    let i = 0; j = 0;
    return global.Buffer.from(data.map((value) => { i += 1; const x = s[i]; j += x; const y = s[j & 255]; s[i] = y; return value ^ s[(y + y) & 255]; }));
  }
  function xGorgon(query, body, timestamp, random) {
    const sdk = global.Buffer.alloc(4); sdk.writeUInt32LE(67503104);
    const input = global.Buffer.concat([md5DigestBuffer(query).subarray(0, 4), body ? md5DigestBuffer(body).subarray(0, 4) : global.Buffer.alloc(4), global.Buffer.alloc(4), sdk, be32(timestamp)]);
    const key = [0x4a, 0x40, 0x16, (random >> 8) & 255, 0x47, 0x6c, 0x01, random & 255];
    const out = rc4Gorgon([...input], key);
    for (let i = 0; i < out.length; i += 1) {
      let value = out[i]; value = ((value >> 4) | (value << 4)) & 255;
      const next = i + 1 < out.length ? out[i + 1] : out[0];
      out[i] = (~(reverseBits((next ^ value) & 255) ^ 20)) & 255;
    }
    return global.Buffer.concat([global.Buffer.from('8404', 'hex'), global.Buffer.from([random & 255, (random >> 8) & 255, 0x40, 0x01]), out]).toString('hex');
  }
  function deviceProto(deviceId) {
    return proto([[1,1,'sint'],[2,2,'sint'],[3,'8662'],[4,deviceId],[5,PROCESS_NONCE],[6,'!noperm!'],[7,-888888,'sint'],[8,-888888,'sint'],[9,3,'sint'],[10,-888888,'sint'],[11,'!notset!'],[12,'Asia/Shanghai,8'],[13,'zh_CN'],[14,4,'sint'],[16,0,'float'],[17,0,'float'],[18,0,'float'],[19,0,'float'],[20,0,'float'],[21,0,'float'],[22,'16'],[23,41,'sint'],[24,36,'sint'],[25,PROCESS_STARTED,'sint'],[26,PROCESS_STARTED,'sint'],[27,PROCESS_STARTED,'sint'],[28,PROCESS_STARTED,'sint'],[29,-1,'sint'],[30,'25053RT47C'],[31,'Redmi'],[32,'25053RT47C'],[33,'25053RT47C'],[34,'Xiaomi'],[35,'Redmi'],[36,'Redmi'],[38,31,'sint']]);
  }
  const SBOX = global.Buffer.from('+n0Ia5xZs0sEXznQOEqRmQBnpiCf9U2Ccybu3xhmgzOAAxn72f6uqqmwUsYL83klTni0NqxdGieeiNu9PGPsSRXBMB/cuFbUbM3KCUPINaPvHvSW0vwOcnuUhNHqRVpiAj/TEoE0K91+5ijypUYTATsh9mE3KSoN7Yyvv51cuyR2D3XkU4nhmI2xmmVwT1RMWKtub4sjxAcRDLrPoKSO2AU9FLLadMPX577Wf95IFj6FkKFVt3dCIsmGUC4X+WQxLJvxbRxEaOPpqJOXyzJX6+Vxaq3AzMfF/WAdoi1Hp+JRaV56zgpBtpWP97mH4DoGEIq1+FvV8LyS/3wvwugbQOwb2r26mJEMsiuDQTRn+wrYdrVGBVlhI3WQhyrjUBVMrLF5667llUcEaPCGPVGLD8qO5LlO8hKCvA7V9+8oJc9bXelqVQLhM76T5/WtnT45JKji+hdX0HoNCDDWuKON/QeaxB5uImSX0h2wv0VmP2zd2yeApxHcpsVS+MC2yFwAc2B7oBkTqsk1SEvTpM2fmfMQREBUfin0Bh+iq6EvPPavhWI2IX9e3yAas7Tm/3KEj2UmlFp36kN4x0rMLBRrxuh0U/zUHM4xcAMYjJY4MonxOl/X+alpt2M3WMI7w3HLnpIBigtNiJu7T21v4P6lSd5WFgntnMEt7oF92XzRLkJbTcGmXepE/UVOG6E/0YnhfS+q26utWcuxzpooyeD2cDlK1/8w9d28VzsRjbLuALbmGlp8+d7EzS6Au7lMpZ+ECMZvQmzwJ+eLOpxR+2chdUExp8ogQyq3v9l68rX4jCwjg0+PYKAEEzcU4wHFY2ZcdIHfWL1okD3SszT0GZMyKdZJrg1L2AeerB4tC0C4crp2EHGo5FYdSP7lwkeR2ocmnR+Ia8CYviUJlzOjhRZef9xuVOn3qcjow3fQgivsAmKKkg4+sA8F8/GWeDiGNhg8JM8KtFPMYWWkx5TVFX5t73kiNRJqjlIGVXtGZFCV4gzt0xcDopuZ6xz8r9Rzafpf9ywev8jh8592gHFIqpStZPuJxmDDMrNN0uBE3V+oscdoIzTJbRJ/t+sVvqnReJOgDJKk10fjisJwqyZBmnmn2BSFj8BvVtCMEbkuPOKdzw7eA11GPs04Qw8zWtkaZWwiO/wwpojqN6K0jY5RnNZA7vn4hPSul+nKCkVnVwQvg1zVxcSCtqORmB9KrJaBbssbCQivGJVJfVTt+hYxOtq4ZvWl8f4QAQZ0zGPffCgl9s6yT4vlvIdpu4YhBwA25wtQWZsc6GJYGWHyvSdeuh3mmUI9DSq13Fsp8C1MU3tqc04/df9LoTUXVXI5INOw/e8C7Hd+5CvbkMEFnnrUUmskEw==','base64');
  function xorBytes(a, b) { const out = global.Buffer.from(a); for (let i = 0; i < out.length; i += 1) out[i] ^= b[i % b.length]; return out; }
  function matrix(bytes) { return Array.from({ length: 4 }, (_v, i) => Array.from(bytes.subarray(i * 4, i * 4 + 4))); }
  function flat(rows) { return global.Buffer.from(rows.flat()); }
  function aesMix(rows) {
    for (let i = 0; i < 4; i += 1) {
      const t=rows[0][i]^rows[1][i]^rows[2][i]^rows[3][i]; const u=rows[0][i];
      const xt=(x)=>((x<<1)^((x&128)?0x1b:0))&255;
      rows[0][i]^=t^xt(rows[0][i]^rows[1][i]); rows[1][i]^=t^xt(rows[1][i]^rows[2][i]);
      rows[2][i]^=t^xt(rows[2][i]^rows[3][i]); rows[3][i]^=t^xt(rows[3][i]^u);
    }
  }
  class AesV3 {
    constructor(key, khronos) {
      this.wordSize=khronos&3; this.box=SBOX.subarray(this.wordSize*256,(this.wordSize+1)*256);
      this.con=[[1,0,2,3],[1,3,0,2],[0,1,3,2],[1,0,2,3]][this.wordSize];
      this.con2=[[1,0,2,3],[2,0,3,1],[0,1,3,2],[1,0,2,3]][this.wordSize];
      this.order=[[0,9,14,11,4,13,2,7,8,1,6,15,12,5,10,3],[0,9,14,15,4,13,2,7,8,1,6,3,12,5,10,11],[0,9,14,7,4,13,2,11,8,1,6,3,12,5,10,15],[0,9,14,11,4,13,2,7,8,1,6,15,12,5,10,3]][this.wordSize];
      const init=[0xca025ddc,0x823dc546,0xc9420583,0xc298225f][this.wordSize];
      const initial=global.Buffer.alloc(16); for(let i=0;i<4;i+=1)initial.writeUInt32LE(init,i*4);
      const mk=xorBytes(initial,key); const expanded=global.Buffer.concat([mk,global.Buffer.alloc(32)]);
      let rounds=8;
      for(let i=4;i<12;i+=1){
        let at=4*(i-1); let a=expanded[at],b=expanded[at+1],c=expanded[at+2],d=expanded[at+3];
        if((i&3)===0){ const t=(u32(init>>((rounds&24)))^this.box[b])&255; b=this.box[c]; c=this.box[d]; d=this.box[a]; a=t; }
        rounds+=2; expanded[at+4]=a^expanded[at-12]; expanded[at+5]=b^expanded[at-11]; expanded[at+6]=c^expanded[at-10]; expanded[at+7]=d^expanded[at-9];
      }
      this.keys=Array.from({length:12},(_v,i)=>Array.from(expanded.subarray(i*4,i*4+4)));
    }
    add(rows,key) { for(let i=0;i<4;i+=1) for(let j=0;j<4;j+=1) rows[i][j]^=key[i][j]; }
    addCon(rows, keys) { for(let i=0;i<4;i+=1) for(let j=0;j<4;j+=1) rows[i][j]^=keys[i][this.con2[j]]; }
    sub(rows) { for(let i=0;i<4;i+=1) for(let j=0;j<4;j+=1) rows[i][j]=this.box[rows[i][j]]; const old=rows.map((x)=>x.slice()); for(let i=0;i<4;i+=1) rows[i]=old[this.con2[i]]; }
    shift(rows) { const b=flat(rows); for(let i=0;i<16;i+=1) rows[Math.floor(i/4)][i%4]=b[this.order[i]]; }
    shiftCon(rows) { const old=rows.map((x)=>x.slice()); for(let i=0;i<4;i+=1) rows[i]=this.con2.map((x)=>old[i][x]); }
    block(value) { const rows=matrix(value); this.addCon(rows,this.keys.slice(0,4)); for(let i=1;i<3;i+=1){this.sub(rows);this.shift(rows);if(i===1){this.shiftCon(rows);aesMix(rows);}this.addCon(rows,this.keys.slice(i*4));}this.add(rows,this.keys.slice(4));return flat(rows); }
    encrypt(data, iv) {
      const source=global.Buffer.from(data); const plaintext=global.Buffer.alloc(32);
      for(let i=0;i<31;i+=1){
        const at=i*8;
        const n0=(source[at]>>4)&2; const n1=n0|(source[at+1]&64); const n2=n1|((source[at+2]>>2)&1);
        const n3=n2|((source[at+3]<<3)&128); const n4=n3|((source[at+4]>>1)&4); const n5=n4|((source[at+5]<<3)&16);
        const n6=n5|((source[at+6]<<5)&32); plaintext[i]=n6|((source[at+7]>>4)&8);
      }
      plaintext[31]=1; const blocks=[]; let previous=global.Buffer.from(iv);
      for(let i=0;i<plaintext.length;i+=16){ const value=this.block(xorBytes(plaintext.subarray(i,i+16),previous)); blocks.push(value); previous=value; }
      const key=global.Buffer.concat(blocks); const out=global.Buffer.from(source);
      for(let i=0;i<31;i+=1){
        const at=i*8; const k=key[i];
        out[at]&=0xdf;out[at]|=(k<<4)&32; out[at+1]&=0xbf;out[at+1]|=k&64; out[at+2]&=0xfb;out[at+2]|=(k<<2)&4;
        out[at+3]&=0xef;out[at+3]|=(k>>3)&16; out[at+4]&=0xf7;out[at+4]|=(k+k)&8; out[at+5]&=0xfd;out[at+5]|=(k>>3)&2;
        out[at+6]&=0xfe;out[at+6]|=(k>>5)&1; out[at+7]&=0x7f;out[at+7]|=(k<<4)&128;
      }
      return global.Buffer.concat([key.subarray(-1),out]);
    }
  }
  function xmxor(data, key) {
    const encoded=global.Buffer.alloc(data.length);
    for(let i=0;i<data.length;i+=1){
      const at=(i*4)&28; const d0=key[at],d1=key[at+1];
      let d2=((((data[i]<<4)|(data[i]>>>4))&255)+d0);
      d2=(~d2)^d1; d2=((((d2&255)<<3)|((d2&255)>>>5))&255); d2=(d2+d1)&255; d2=(d2^d0)&255;
      encoded[data.length-i-1]=(~d2)&255;
    }
    let last=encoded[encoded.length-1]^encoded[encoded.length-2]; const first=encoded[0];
    encoded[0]=(~last+first)&255;
    encoded[1]=((encoded[0]^encoded[encoded.length-1]^254)+encoded[1])&255;
    encoded[2]=(encoded[2]+((last-first)^(((encoded[1]<<3)|(encoded[1]>>>5))&255)^2))&255;
    for(let i=0;i<encoded.length-4;i+=1){ const temp=(((encoded[i+2]<<3)|(encoded[i+2]>>>5))&255)^encoded[i+1]^(i+3); encoded[i+3]=(~temp+encoded[i+3])&255; }
    encoded[encoded.length-1]^=encoded[encoded.length-2];
    let sum=0; for(let i=0;i<encoded.length-1;i+=1) sum+=encoded[i+1];
    encoded[0]=((encoded[0]^encoded[1])+sum)&255; return encoded;
  }
  function keyHash(signKey, random) {
    const input=global.Buffer.concat([signKey,le32(random),signKey]); const hash=sm3(input);
    const d1=(random>>16)&255; let d2=((d1<<11)|(random>>>24))^(d1>>5)^d1; d2=(~d2)>>>0; return [hash,le32(d2)];
  }
  function buildMedusa(url, body, khronos, device) {
    const bodyMd5=body?md5DigestBuffer(body):global.Buffer.alloc(16);
    const querySm3=sm3(url.split('?')[1]); const ts=le32(khronos);
    const queryBodyTs=hashF13(querySm3,bodyMd5,ts,khronos);
    const nested=proto([[1,111,'sint'],[2,10,'sint'],[3,694367,'sint'],[5,586952199,'sint']]);
    const messageRand=Math.floor(Math.random()*0x100000000);
    const envLaunch=Math.floor(Math.random()*21)+100; const envPid=Math.floor(Math.random()*2000)+10001;
    const env=proto([[1,envLaunch,'sint'],[2,146331399,'sint'],[3,146331396,'sint'],[5,7,'sint'],[6,'v04.06.04.03-bugfix'],[7,envPid,'sint'],[12,deviceProto(device.device_id),'message'],[13,proto([[1,Math.floor(Date.now()/1000),'sint'],[2,-2,'sint'],[4,200,'sint']]),'message'],[14,device.version_name||'7.3.9.32']]);
    const queryHash=sm3(global.Buffer.concat([global.Buffer.from(url.split('?')[1]),bodyMd5,global.Buffer.from('none')]));
    const message=proto([[1,global.Buffer.from('f7e85ffad7d7dc3bd62ac87057cf6118','hex'),'bytes'],[2,3,'sint'],[3,messageRand,'sint'],[4,'8662'],[5,device.device_id],[6,'1588093228'],[7,device.version_name||'7.3.9.32'],[8,'v04.06.04-ml-android'],[9,67503104,'sint'],[10,global.Buffer.from('4001000000000000','hex'),'bytes'],[12,khronos,'sint'],[13,queryBodyTs,'bytes'],[14,querySm3.subarray(0,6),'bytes'],[15,nested,'message'],[16,PROCESS_NONCE],[17,khronos,'sint'],[19,queryHash,'bytes'],[20,'none'],[21,312,'sint'],[23,env,'message'],[24,'{"cmr":16777216,"cmr2":16777216,"un_h":1879194040,"vpn":0,"kd":0,"fkd":3672518972,"pd":-1872573247,"dyn":"","do":0,"tk":true}']]);
    const random=Math.floor(Math.random()*0x100000000);
    const [hash,seed]=keyHash(global.Buffer.from('8ebdfa3806ecc5cee79423e6029ed82540bc2218bb7eaef71cb691f7aa8aa2f5','hex'),random);
    let transformed=xmxor(message,hash);
    transformed=global.Buffer.concat([global.Buffer.from('4001000000000000','hex'),transformed]).reverse();
    for(let i=0;i<transformed.length;i+=1) transformed[i]^=seed[(~i)&3];
    const check=((querySm3[0]&63)<<14)|0x18000001|((queryBodyTs[0]&63)<<8);
    const xmRand=Math.floor(Math.random()*0x100000000);
    const packed=global.Buffer.concat([global.Buffer.from([0x35]),le32(xmRand),le32(check),transformed,global.Buffer.from([random>>16,random>>24])]);
    const encrypted=new AesV3(global.Buffer.from('f1593376766ea98d34f31b057a9d5be4','hex'),khronos).encrypt(packed,global.Buffer.from('1fe109a4125283f418de9e051a969e12','hex'));
    const version=global.Buffer.from('03000000f7e85ffad7d7dc3bd62ac87057cf6118','hex');
    const prefix=global.Buffer.alloc(20); for(let i=0;i<20;i+=4) prefix.writeUInt32LE(u32(version.readUInt32LE(i)^khronos),i);
    return global.Buffer.concat([prefix,global.Buffer.from([random&255,(random>>8)&255,0,1]),encrypted]).toString('base64');
  }
  function helios(khronos) {
    const random = Math.floor(Math.random() * 0x100000000);
    const data = global.Buffer.concat([le32(random), global.Buffer.from('8662')]);
    const digest = md5DigestBuffer(data);
    const ascii = global.Buffer.from(digest.toString('hex'), 'ascii');
    const words = []; for (let i = 0; i < 4; i += 1) words.push(ascii.readBigUInt64LE(i * 8));
    const table = [words[0]]; let b0 = words[0]; let b8 = words[1]; words.splice(0, 2);
    for (let i = 0; i < 34; i += 1) {
      let x8 = BigInt.asUintN(64, ror64(b8, 8) + b0); x8 = BigInt.asUintN(64, x8 ^ BigInt(i));
      words.push(x8); x8 = BigInt.asUintN(64, x8 ^ ror64(b0, 61)); table.push(x8); b0 = x8; b8 = words.shift();
    }
    const text = global.Buffer.from(khronos + '-1588093228-8662');
    const pad = global.Buffer.alloc(Math.ceil((text.length + 1) / 16) * 16, 16 - (text.length % 16)); text.copy(pad);
    const output = [];
    for (let at = 0; at < pad.length; at += 16) {
      let a = pad.readBigUInt64LE(at); let b = pad.readBigUInt64LE(at + 8);
      for (let i = 0; i < 34; i += 1) { b = BigInt.asUintN(64, table[i] ^ (a + ror64(b, 8))); a = BigInt.asUintN(64, b ^ ror64(a, 61)); }
      const block = global.Buffer.alloc(16); block.writeBigUInt64LE(a); block.writeBigUInt64LE(b, 8); output.push(block);
    }
    return global.Buffer.concat([le32(random), ...output]).toString('base64');
  }

  function pythonUrlEncode(values) {
    return Object.entries(values).map(([key, value]) => {
      const encode = (item) => encodeURIComponent(String(item == null ? '' : item))
        .replace(/[!'()]/g, (ch) => '%' + ch.charCodeAt(0).toString(16).toUpperCase());
      return encode(key) + '=' + encode(value);
    }).join('&');
  }

  function branchOf(url, body, khronos) {
    const bodyMd5 = body ? md5DigestBuffer(body) : global.Buffer.alloc(16);
    const q = sm3(url.split('?')[1]);
    const iv = getIv(getIv(getIv(0x20230928, q), bodyMd5), le32(khronos));
    const low = iv & 15;
    return low - (((low * 171) >> 9) * 3);
  }

  // --- 4b. 纯 JS x-argus / x-ladon (Port of tsukiyo-zero/hongguoTV Argus.kt / fqapp, 兼容 WebView 无 Node crypto) ---
  const U64_MASK = 0xffffffffffffffffn;
  function rol64(v, c) { const n = BigInt(c) & 63n, x = BigInt(v) & U64_MASK; return ((x << n) | (x >> (64n - n))) & U64_MASK; }

  const AES_SBOX = new Uint8Array([
    0x63,0x7c,0x77,0x7b,0xf2,0x6b,0x6f,0xc5,0x30,0x01,0x67,0x2b,0xfe,0xd7,0xab,0x76,
    0xca,0x82,0xc9,0x7d,0xfa,0x59,0x47,0xf0,0xad,0xd4,0xa2,0xaf,0x9c,0xa4,0x72,0xc0,
    0xb7,0xfd,0x93,0x26,0x36,0x3f,0xf7,0xcc,0x34,0xa5,0xe5,0xf1,0x71,0xd8,0x31,0x15,
    0x04,0xc7,0x23,0xc3,0x18,0x96,0x05,0x9a,0x07,0x12,0x80,0xe2,0xeb,0x27,0xb2,0x75,
    0x09,0x83,0x2c,0x1a,0x1b,0x6e,0x5a,0xa0,0x52,0x3b,0xd6,0xb3,0x29,0xe3,0x2f,0x84,
    0x53,0xd1,0x00,0xed,0x20,0xfc,0xb1,0x5b,0x6a,0xcb,0xbe,0x39,0x4a,0x4c,0x58,0xcf,
    0xd0,0xef,0xaa,0xfb,0x43,0x4d,0x33,0x85,0x45,0xf9,0x02,0x7f,0x50,0x3c,0x9f,0xa8,
    0x51,0xa3,0x40,0x8f,0x92,0x9d,0x38,0xf5,0xbc,0xb6,0xda,0x21,0x10,0xff,0xf3,0xd2,
    0xcd,0x0c,0x13,0xec,0x5f,0x97,0x44,0x17,0xc4,0xa7,0x7e,0x3d,0x64,0x5d,0x19,0x73,
    0x60,0x81,0x4f,0xdc,0x22,0x2a,0x90,0x88,0x46,0xee,0xb8,0x14,0xde,0x5e,0x0b,0xdb,
    0xe0,0x32,0x3a,0x0a,0x49,0x06,0x24,0x5c,0xc2,0xd3,0xac,0x62,0x91,0x95,0xe4,0x79,
    0xe7,0xc8,0x37,0x6d,0x8d,0xd5,0x4e,0xa9,0x6c,0x56,0xf4,0xea,0x65,0x7a,0xae,0x08,
    0xba,0x78,0x25,0x2e,0x1c,0xa6,0xb4,0xc6,0xe8,0xdd,0x74,0x1f,0x4b,0xbd,0x8b,0x8a,
    0x70,0x3e,0xb5,0x66,0x48,0x03,0xf6,0x0e,0x61,0x35,0x57,0xb9,0x86,0xc1,0x1d,0x9e,
    0xe1,0xf8,0x98,0x11,0x69,0xd9,0x8e,0x94,0x9b,0x1e,0x87,0xe9,0xce,0x55,0x28,0xdf,
    0x8c,0xa1,0x89,0x0d,0xbf,0xe6,0x42,0x68,0x41,0x99,0x2d,0x0f,0xb0,0x54,0xbb,0x16
  ]);
  const AES_RCON = [0x01,0x02,0x04,0x08,0x10,0x20,0x40,0x80,0x1b,0x36];
  function aesKeyExpansion(key16) {
    const rk = new Uint8Array(176);
    rk.set(key16, 0);
    for (let i = 4; i < 44; i++) {
      let t0 = rk[(i - 1) * 4], t1 = rk[(i - 1) * 4 + 1], t2 = rk[(i - 1) * 4 + 2], t3 = rk[(i - 1) * 4 + 3];
      if (i % 4 === 0) {
        const nt0 = AES_SBOX[t1] ^ AES_RCON[(i / 4) - 1];
        t1 = AES_SBOX[t2]; t2 = AES_SBOX[t3]; t3 = AES_SBOX[t0]; t0 = nt0;
      }
      rk[i * 4] = rk[(i - 4) * 4] ^ t0;
      rk[i * 4 + 1] = rk[(i - 4) * 4 + 1] ^ t1;
      rk[i * 4 + 2] = rk[(i - 4) * 4 + 2] ^ t2;
      rk[i * 4 + 3] = rk[(i - 4) * 4 + 3] ^ t3;
    }
    return rk;
  }
  function aes128EncryptBlock(block16, rk) {
    const s = new Uint8Array(block16);
    const xtime = (x) => ((x << 1) ^ (x & 0x80 ? 0x1b : 0)) & 0xff;
    const addRk = (r) => { for (let i = 0; i < 16; i++) s[i] ^= rk[r * 16 + i]; };
    const subBytes = () => { for (let i = 0; i < 16; i++) s[i] = AES_SBOX[s[i]]; };
    const shiftRows = () => {
      let t = s[1]; s[1] = s[5]; s[5] = s[9]; s[9] = s[13]; s[13] = t;
      t = s[2]; s[2] = s[10]; s[10] = t; t = s[6]; s[6] = s[14]; s[14] = t;
      t = s[15]; s[15] = s[11]; s[11] = s[7]; s[7] = s[3]; s[3] = t;
    };
    const mixCols = () => {
      for (let c = 0; c < 4; c++) {
        const i = c * 4;
        const a0 = s[i], a1 = s[i + 1], a2 = s[i + 2], a3 = s[i + 3];
        const u = a0 ^ a1 ^ a2 ^ a3;
        s[i] ^= u ^ xtime(a0 ^ a1);
        s[i + 1] ^= u ^ xtime(a1 ^ a2);
        s[i + 2] ^= u ^ xtime(a2 ^ a3);
        s[i + 3] ^= u ^ xtime(a3 ^ a0);
      }
    };
    addRk(0);
    for (let r = 1; r <= 9; r++) { subBytes(); shiftRows(); mixCols(); addRk(r); }
    subBytes(); shiftRows(); addRk(10);
    return s;
  }
  function aes128CbcEncrypt(data, key16, iv16) {
    const rk = aesKeyExpansion(key16);
    const out = global.Buffer.alloc(data.length);
    let prev = new Uint8Array(iv16);
    const blk = new Uint8Array(16);
    for (let off = 0; off < data.length; off += 16) {
      for (let j = 0; j < 16; j++) blk[j] = data[off + j] ^ prev[j];
      const enc = aes128EncryptBlock(blk, rk);
      out.set(enc, off);
      prev = enc;
    }
    return out;
  }

  class ArgusProtoBuf {
    constructor() { this.chunks = []; }
    _writeVarint(v) {
      let n = BigInt(v) & 0xffffffffn;
      while (n >= 128n) { this.chunks.push(Number((n & 127n) | 128n)); n >>= 7n; }
      this.chunks.push(Number(n & 127n));
    }
    putVarint(idx, v) { this._writeVarint((BigInt(idx) << 3n) | 0n); this._writeVarint(v); return this; }
    putBytes(idx, data) {
      const b = global.Buffer.from(data);
      this._writeVarint((BigInt(idx) << 3n) | 2n);
      this._writeVarint(b.length);
      for (let i = 0; i < b.length; i += 1) this.chunks.push(b[i]);
      return this;
    }
    putUtf8(idx, s) { return this.putBytes(idx, global.Buffer.from(String(s), 'utf8')); }
    putProtobuf(idx, nested) { return this.putBytes(idx, nested.toBuf()); }
    toBuf() { return global.Buffer.from(this.chunks); }
  }

  const SIMON_Z = 0x3DC94C3A046D678Bn;
  function simonKeyExpansion(k) {
    const key = new Array(72).fill(0n);
    for (let i = 0; i < 4; i += 1) key[i] = k[i] & U64_MASK;
    for (let i = 4; i < 72; i += 1) {
      let tmp = ror64(key[i - 1], 3) ^ key[i - 3];
      tmp ^= ror64(tmp, 1);
      const bit = (SIMON_Z >> BigInt((i - 4) % 62)) & 1n;
      key[i] = ((~key[i - 4]) & U64_MASK) ^ tmp ^ bit ^ 3n;
    }
    return key;
  }
  function simonEncrypt(xInput, x1Input, key) {
    let xi = xInput & U64_MASK;
    let xi1 = x1Input & U64_MASK;
    for (let i = 0; i < key.length; i += 1) {
      const tmp = xi1;
      const f = rol64(xi1, 1) & rol64(xi1, 8);
      xi1 = xi ^ f ^ rol64(xi1, 2) ^ key[i];
      xi = tmp;
    }
    return [xi, xi1];
  }
  function queryParamValue(query, name) {
    const parts = String(query || '').split('&');
    for (let i = 0; i < parts.length; i += 1) {
      const part = parts[i];
      const eq = part.indexOf('=');
      const k = eq < 0 ? part : part.slice(0, eq);
      let dk = k;
      try { dk = decodeURIComponent(k.replace(/\+/g, ' ')); } catch (_) {}
      if (dk === name) {
        const val = eq < 0 ? '' : part.slice(eq + 1);
        try { return decodeURIComponent(val.replace(/\+/g, ' ')); } catch (_) { return val; }
      }
    }
    return null;
  }
  function pkcs7Pad16(buf) {
    const pad = 16 - (buf.length % 16);
    return global.Buffer.concat([buf, global.Buffer.alloc(pad, pad)]);
  }
  const ARGUS_SIGN_KEY = global.Buffer.from('fc78e0a9657a0c748ce51559903ccf03510e51d3cff232d71343e88a321c5304', 'hex');
  const ARGUS_AES_KEY = global.Buffer.from('d31e3718288a1027baab59f146a09a9c', 'hex');
  const ARGUS_AES_IV = global.Buffer.from('ea180a0336ed352fcd24e4d50018ae54', 'hex');
  const ARGUS_MAGIC8 = global.Buffer.from('f2f7fcfff2f7fcff', 'hex');
  const ARGUS_TAIL9 = global.Buffer.from('eafb2cfe8568519154', 'hex');
  const ARGUS_SIMON_RK = simonKeyExpansion([
    ARGUS_SIGN_KEY.readBigUInt64LE(0),
    ARGUS_SIGN_KEY.readBigUInt64LE(8),
    ARGUS_SIGN_KEY.readBigUInt64LE(16),
    ARGUS_SIGN_KEY.readBigUInt64LE(24),
  ]);
  const PLAYER_LICENSE_ID = 1611921764;

  function argusSign(query, stubHex, ts, aid, licenseId, deviceId, installId, randField) {
    const bodyHash = !stubHex ? sm3(global.Buffer.alloc(16)).subarray(0, 6) : sm3(global.Buffer.from(stubHex, 'hex')).subarray(0, 6);
    const queryHash = !query ? sm3(global.Buffer.alloc(16)).subarray(0, 6) : sm3(global.Buffer.from(query, 'utf8')).subarray(0, 6);
    const bean = new ArgusProtoBuf();
    bean.putVarint(1, 1077940818);
    bean.putVarint(2, 2);
    bean.putVarint(3, randField >>> 0);
    bean.putUtf8(4, String(aid === 0 ? 1967 : aid));
    bean.putUtf8(5, deviceId);
    bean.putUtf8(6, String(licenseId === 0 ? PLAYER_LICENSE_ID : licenseId));
    bean.putUtf8(7, queryParamValue(query, 'version_name') || '');
    bean.putUtf8(8, 'v04.04.05-ov-android');
    bean.putVarint(9, 134744640);
    bean.putBytes(10, global.Buffer.alloc(8));
    bean.putVarint(11, 0);
    bean.putVarint(12, (BigInt(ts) << 1n) & 0xffffffffn);
    bean.putBytes(13, bodyHash);
    bean.putBytes(14, queryHash);
    const sub15 = new ArgusProtoBuf();
    sub15.putVarint(1, 1).putVarint(2, 1).putVarint(3, 1).putVarint(7, 0xC792ECCC);
    bean.putProtobuf(15, sub15);
    bean.putUtf8(16, installId);
    bean.putUtf8(20, 'none');
    bean.putVarint(21, 738);
    const sub23 = new ArgusProtoBuf();
    sub23.putUtf8(1, 'NX551J').putVarint(2, 8196).putVarint(4, 0x80E0D800);
    bean.putProtobuf(23, sub23);
    bean.putVarint(25, 2);

    const pb = pkcs7Pad16(bean.toBuf());
    const encPb = global.Buffer.alloc(pb.length);
    for (let i = 0; i < pb.length; i += 16) {
      const ct = simonEncrypt(pb.readBigUInt64LE(i), pb.readBigUInt64LE(i + 8), ARGUS_SIMON_RK);
      encPb.writeBigUInt64LE(ct[0], i);
      encPb.writeBigUInt64LE(ct[1], i + 8);
    }
    const un = global.Buffer.concat([ARGUS_MAGIC8, encPb, ARGUS_TAIL9]);
    const buf = global.Buffer.from(un);
    for (let i = 8; i < un.length; i += 1) buf[i] = un[i] ^ ARGUS_MAGIC8[i % 8];
    buf.reverse();
    const padded = pkcs7Pad16(global.Buffer.concat([buf, global.Buffer.from('ao', 'ascii')]));
    const encrypted = aes128CbcEncrypt(padded, ARGUS_AES_KEY, ARGUS_AES_IV);
    return global.Buffer.concat([global.Buffer.from([0xf2, 0x81]), encrypted]).toString('base64');
  }

  function ladonEncrypt(khronos, lcId, aid, randomBytes) {
    const dataStr = `${khronos}-${lcId}-${aid}`;
    const md5Hex = pureJsMd5(global.Buffer.concat([randomBytes, global.Buffer.from(String(aid), 'utf8')]));
    const htBytes = global.Buffer.alloc(288);
    global.Buffer.from(md5Hex, 'utf8').copy(htBytes, 0, 0, 32);
    let b0 = htBytes.readBigUInt64LE(0);
    let b8 = htBytes.readBigUInt64LE(8);
    const temp = [htBytes.readBigUInt64LE(16), htBytes.readBigUInt64LE(24)];
    for (let i = 0; i < 34; i += 1) {
      let x8 = (ror64(b8, 8) + b0) & U64_MASK;
      x8 ^= BigInt(i);
      temp.push(x8);
      x8 ^= rol64(b0, 3);
      htBytes.writeBigUInt64LE(x8, (i + 1) * 8);
      b0 = x8;
      b8 = temp.shift();
    }
    const ht = [];
    for (let i = 0; i < 36; i += 1) ht.push(htBytes.readBigUInt64LE(i * 8));
    const input = pkcs7Pad16(global.Buffer.from(dataStr, 'utf8'));
    const out = global.Buffer.alloc(input.length);
    for (let i = 0; i < input.length; i += 16) {
      let d0 = input.readBigUInt64LE(i);
      let d1 = input.readBigUInt64LE(i + 8);
      for (let r = 0; r < 34; r += 1) {
        d1 = ht[r] ^ ((d0 + ror64(d1, 8)) & U64_MASK);
        d0 = d1 ^ rol64(d0, 3);
      }
      out.writeBigUInt64LE(d0, i);
      out.writeBigUInt64LE(d1, i + 8);
    }
    return global.Buffer.concat([randomBytes, out]).toString('base64');
  }

  function playerSignerHeaders(query, bodyBuffer, ts, ticket) {
    const aid = Number(queryParamValue(query, 'aid') || 1967);
    const deviceId = queryParamValue(query, 'device_id') || '';
    const stub = bodyBuffer && bodyBuffer.length > 0 ? pureJsMd5(bodyBuffer) : '';
    const randBytes = global.Buffer.from([
      Math.floor(Math.random() * 256),
      Math.floor(Math.random() * 256),
      Math.floor(Math.random() * 256),
      Math.floor(Math.random() * 256)
    ]);
    const randInt = Math.floor(Math.random() * 0x100000000) >>> 0;
    const headers = {
      'x-ss-req-ticket': String(ticket),
      'x-khronos': String(ts),
      'x-ladon': ladonEncrypt(ts, PLAYER_LICENSE_ID, aid, randBytes),
      'x-argus': argusSign(query, stub, ts, aid, PLAYER_LICENSE_ID, deviceId, '', randInt),
    };
    if (stub) headers['x-ss-stub'] = stub;
    return headers;
  }

  function signPlaybackReal(base, values, body = null, device = {}) {
    const bodyBuffer = body == null ? null : (global.Buffer.isBuffer(body) ? body : global.Buffer.from(body));
    const now = Date.now();
    const ts = Math.floor(now / 1000);
    const query = pythonUrlEncode({ ...values, _rticket: String(now) });
    const url = base + '?' + query;
    const realHeaders = playerSignerHeaders(query, bodyBuffer, ts, now);
    const headers = {
      'User-Agent': PLAYBACK_UA,
      'Accept': 'application/json; charset=utf-8,application/x-protobuf',
      ...realHeaders,
    };
    if (device?.cookie) headers['Cookie'] = device.cookie;
    if (bodyBuffer) headers['Content-Type'] = 'application/json; charset=utf-8';
    return { url, headers, body: bodyBuffer };
  }

  function playbackProfile(identity) {
    const devId = identity?.device_id || identity?.deviceId || '955953174035017';
    const instId = identity?.iid || identity?.install_id || identity?.installId || '955953173252697';
    const cleanCdid = identity?.cdid || 'de83c8c2-85eb-42e7-84d6-68b89a90c05f';
    const cleanId = {
      device_id: String(devId),
      iid: String(instId),
      cdid: String(cleanCdid),
    };
    return {
      ...DEVICE_BASE,
      ...cleanId,
      version_code: '73932',
      manifest_version_code: '73932',
      update_version_code: '73932',
      pv_player: '73932',
      version_name: '7.3.9.32',
    };
  }

  function signPlaybackRequest(base, values, body = null, device = {}) {
    const bodyBuffer = body == null ? null : (global.Buffer.isBuffer(body) ? body : global.Buffer.from(body));
    const now = Date.now();
    const ts = Math.floor(now / 1000);
    for (let offset = 0; offset < 128; offset += 1) {
      const ticket = now + offset;
      const query = pythonUrlEncode({ ...values, _rticket: String(ticket) });
      const url = base + '?' + query;
      if (branchOf(url, bodyBuffer, ts) !== 0) continue;
      const random = Math.floor(Math.random() * 65536);
      const headers = {
        'User-Agent': PLAYBACK_UA,
        'Accept': 'application/json; charset=utf-8,application/x-protobuf',
        'x-ss-req-ticket': String(ticket),
        'sdk-version': '2',
        'x-xs-from-web': '0',
        'x-khronos': String(ts),
        'x-ladon': be32(ts).toString('base64'),
        'x-argus': le32(ts).toString('base64'),
        'x-gorgon': xGorgon(query, bodyBuffer, ts, random),
        'x-helios': helios(ts),
        'x-medusa': buildMedusa(url, bodyBuffer, ts, device),
      };
      if (device?.cookie) headers['Cookie'] = device.cookie;
      if (bodyBuffer) {
        headers['Content-Type'] = 'application/json; charset=utf-8';
        headers['x-ss-stub'] = md5Hex(bodyBuffer);
      }
      return { url, headers, body: bodyBuffer };
    }
    throw new Error('无法找到 branchOf === 0 的有效签名票据');
  }

  // 纯 JS Spade_a -> CENC AES-CTR 16 字节密钥推导
  function deriveContentKey(value) {
    try {
      const raw = global.Buffer.from(String(value).replace(/-/g, '+').replace(/_/g, '/'), 'base64');
      if (raw.length < 3) return null;
      let v8 = raw.length - (raw[0] ^ raw[1] ^ raw[2]) + 47;
      v8 = Math.min(v8, raw.length - 1);
      if (v8 < 33) return null;
      const work = global.Buffer.from(raw.subarray(1, 1 + v8));
      let a = 85, b = 246;
      for (let i = 0; i < v8; i += 1) {
        const old = work[i];
        const previous = i & 1 ? a : b;
        if (i & 1) a = old; else b = old;
        const pop = i.toString(2).split('1').length - 1;
        work[i] = (-21 - pop + (previous ^ old)) & 255;
      }
      const hex = work.subarray(1, 33).toString('ascii');
      if (!/^[0-9a-f]{32}$/i.test(hex)) return null;
      return hex.toLowerCase();
    } catch (_) {
      return null;
    }
  }

  // --- 5. HongguoRuleEngine 对外统一桥接对象 ---
  const HongguoRuleEngine = {
    version: ENGINE_VERSION,

    /**
     * 生成官方单集直拉请求：
     * 主通道优先走高可用 GET video_tab/multi_video_model/v1/，辅以 POST 备选与 Web 直解通道
     */
    buildPlayRequest: function(seriesId, vid, episodeNum, identity) {
      if (typeof identity === 'string') {
        try { identity = JSON.parse(identity); } catch (_) { identity = {}; }
      }
      identity = identity || {};
      const profile = playbackProfile(identity);
      const targetVid = String(vid || seriesId);

      // 主通道：videoTabRequest (GET) - 已实测合法激活设备 100% 吐 200 完整全码率 JSON
      const tabParams = {
        ...profile,
        video_id: targetVid,
        video_id_type: '0',
        device_level: '1',
        need_all_video_definition: '1',
        need_mp4_align: '0',
        use_os_player: '0',
        video_platform: '1024',
        source: '0',
        from_video_id: '',
      };
      const signedTab = signPlaybackReal(VIDEO_TAB_API, tabParams, null, profile);

      // 备用通道：POST multi_video_model
      const vidList = targetVid.split(',').map(s => s.trim()).filter(Boolean);
      const postPayload = JSON.stringify({
        biz_param: { detail_page_version: 0, device_level: 3, disable_digg_stat: false, need_all_video_definition: true, need_mp4_align: false, use_os_player: false, use_server_dns: false, video_platform: 1024 },
        mixed_video_id_map: { '1004': vidList.length > 0 ? vidList : [targetVid] }
      });
      const signedPost = signPlaybackReal(VIDEO_API, profile, postPayload, profile);

      return JSON.stringify({
        url: signedTab.url,
        method: 'GET',
        headers: signedTab.headers,
        body: null,
        backup_url: signedPost.url,
        backup_method: 'POST',
        backup_headers: signedPost.headers,
        backup_body: postPayload,
        web_url: 'https://hongguoduanju.com/player/' + encodeURIComponent(String(seriesId || '_')) + '/' + encodeURIComponent(targetVid)
      });
    },

    parsePlayResponse: function(responseInput, seriesId, vid, episodeNum, supportsHevc = true) {
      let data;
      try {
        data = typeof responseInput === 'string' ? JSON.parse(responseInput) : responseInput;
      } catch (e) {
        return JSON.stringify({ code: -1, error: 'JSON parse error: ' + e.message });
      }
      const apiCode = data?.Code ?? data?.code ?? 0;
      if (Number(apiCode) !== 0) {
        return JSON.stringify({ code: Number(apiCode) || -1, error: data?.message || 'Official API error' });
      }

      const targetVid = String(vid || seriesId);
      const dataMap = data?.data?.video_model_data || data?.data;
      let entry = dataMap?.[targetVid];
      if (!entry && dataMap && typeof dataMap === 'object') {
        const firstKey = Object.keys(dataMap).find(k => dataMap[k]?.video_model);
        if (firstKey) entry = dataMap[firstKey];
      }

      let model = entry?.video_model || data?.data?.video_model;
      let info = typeof model === 'string' ? (() => { try { return JSON.parse(model); } catch(_) { return null; } })() : model;
      if (!info && entry) info = entry;
      if (!info && data?.data) info = data.data;

      // 支持 array 或 object 形式的 video_list
      const rawVideoList = info?.video_list;
      const items = Array.isArray(rawVideoList)
        ? rawVideoList.map((item, idx) => ({ key: String(idx), item }))
        : (rawVideoList && typeof rawVideoList === 'object')
          ? Object.keys(rawVideoList).map(k => ({ key: k, item: rawVideoList[k] }))
          : [];

      const streams = {};
      const backupStreams = {};
      const encryptedStreams = {};
      const encryptedBackupStreams = {};
      let contentKey = null;
      let kid = null;
      let keySeed = info?.key_seed || null;
      let bestScore = -1;
      let primaryStreamUrl = null;
      let sawBytevc2 = false;

      function cleanCandidateUrl(u) {
        return u.replace(/\\\//g, '/').replace(/\\u0026/g, '&').replace(/&amp;/g, '&').trim();
      }

      function appendDistinct(list, val) {
        if (val && list.indexOf(val) === -1) list.push(val);
      }

      for (const { key, item } of items) {
        if (!item) continue;
        const codec = String(item.codec_type || item.video_meta?.codec_type || '').toLowerCase();
        if (codec === 'bytevc2') {
          sawBytevc2 = true;
          continue; // 跳过 Android 不通用的 bytevc2
        }
        const isHevc = ['hevc', 'h265', 'hvc1', 'hev1', 'bytevc1'].includes(codec);
        if (!supportsHevc && isHevc) continue;

        const candidates = [];
        if (typeof item.main_url === 'string' && item.main_url.trim()) candidates.push(item.main_url.trim());
        if (typeof item.backup_url === 'string' && item.backup_url.trim()) candidates.push(item.backup_url.trim());
        if (Array.isArray(item.backup_url_list)) {
          for (let i = 0; i < item.backup_url_list.length; i++) {
            const u = item.backup_url_list[i];
            if (typeof u === 'string' && u.trim()) candidates.push(u.trim());
          }
        }
        if (candidates.length === 0) continue;

        if (!contentKey) {
          const spadeA = item.spade_a || item.encrypt_info?.spade_a;
          if (spadeA) contentKey = deriveContentKey(spadeA);
          if (item.encrypt_info?.kid) kid = String(item.encrypt_info.kid).toLowerCase();
        }

        const meta = item.video_meta || {};
        const width = Number(item.vwidth || item.width || meta.vwidth || meta.width || 0);
        const height = Number(item.vheight || item.height || meta.vheight || meta.height || 0);
        const minDim = (width && height) ? Math.min(width, height) : 0;
        const defText = String(item.quality_desc || item.definition || meta.definition || key).toLowerCase();

        let tier = '360P';
        let tierRank = 1;
        if (minDim >= 1000 || defText.includes('1080')) { tier = '1080P'; tierRank = 5; }
        else if (minDim >= 700 || defText.includes('720')) { tier = '720P'; tierRank = 4; }
        else if (minDim >= 500 || defText.includes('540')) { tier = '540P'; tierRank = 3; }
        else if (minDim >= 450 || defText.includes('480')) { tier = '480P'; tierRank = 2; }

        let chosenPrimaryPlain = null;
        for (let i = 0; i < candidates.length; i++) {
          const rawUrl = candidates[i];
          const isEncryptedUrl = !/^https?:\/\//i.test(rawUrl) && !!keySeed;
          const clean = isEncryptedUrl ? rawUrl : cleanCandidateUrl(rawUrl);

          if (isEncryptedUrl) {
            if (!encryptedStreams[tier]) {
              encryptedStreams[tier] = clean;
            } else if (encryptedStreams[tier] !== clean) {
              if (!encryptedBackupStreams[tier]) encryptedBackupStreams[tier] = [];
              appendDistinct(encryptedBackupStreams[tier], clean);
            }
          } else {
            if (!streams[tier]) {
              streams[tier] = clean;
              if (!chosenPrimaryPlain) chosenPrimaryPlain = clean;
            } else if (streams[tier] !== clean) {
              if (!backupStreams[tier]) backupStreams[tier] = [];
              appendDistinct(backupStreams[tier], clean);
            }
          }
        }

        const score = tierRank * 10 + (isHevc ? 0 : 1); // 同清晰度优先 h264 兼容性，更高清晰度优先
        if (score > bestScore && chosenPrimaryPlain) {
          bestScore = score;
          primaryStreamUrl = chosenPrimaryPlain;
        }
      }

      const primary = primaryStreamUrl || streams['1080P'] || streams['720P'] || streams['540P'] || streams['480P'] || Object.values(streams)[0];
      if (primary) {
        if (!streams['1080P']) streams['1080P'] = primary;
        if (!streams['720P']) streams['720P'] = primary;
        if (!streams['480P']) streams['480P'] = primary;
      }

      const expireEpoch = Number(entry?.expire_time || info?.url_expire || 0);
      const nowSec = Math.floor(Date.now() / 1000);
      const ttlSeconds = (expireEpoch > nowSec) ? Math.min(Math.max(expireEpoch - nowSec, 300), 14400) : 7200;

      function extractFallbackUrl(rawFb) {
        if (!rawFb) return null;
        if (typeof rawFb === 'string') {
          const trimmed = rawFb.trim();
          if (trimmed.startsWith('http')) return trimmed;
          try {
            const parsed = JSON.parse(trimmed);
            return typeof parsed?.fallback_api === 'string' ? parsed.fallback_api : null;
          } catch (_) { return null; }
        }
        if (Array.isArray(rawFb)) {
          return typeof rawFb[0] === 'string' && rawFb[0].startsWith('http') ? rawFb[0] : null;
        }
        if (typeof rawFb === 'object') {
          const candidate = rawFb.fallback_api || rawFb.url;
          return typeof candidate === 'string' && candidate.startsWith('http') ? candidate : null;
        }
        return null;
      }

      const hasValidOutput = Object.keys(streams).length > 0 || Object.keys(encryptedStreams).length > 0;
      const fallbackUrl = hasValidOutput ? null : extractFallbackUrl(info?.fallback_api);
      const outCode = hasValidOutput ? 0 : (fallbackUrl ? 1 : -1);
      const isBytevc2Only = !hasValidOutput && !fallbackUrl && sawBytevc2;

      return JSON.stringify({
        code: outCode,
        series_id: String(seriesId),
        vid: targetVid,
        episode: Number(episodeNum),
        default_quality: streams['1080P'] ? '1080P' : (Object.keys(streams)[0] || '1080P'),
        streams: streams,
        backup_streams: Object.keys(backupStreams).length > 0 ? backupStreams : null,
        encrypted_streams: Object.keys(encryptedStreams).length > 0 ? encryptedStreams : null,
        encrypted_backup_streams: Object.keys(encryptedBackupStreams).length > 0 ? encryptedBackupStreams : null,
        key_seed: keySeed,
        content_key_hex: contentKey,
        kid: kid,
        ttl_seconds: ttlSeconds,
        fallback_api: fallbackUrl,
        version: ENGINE_VERSION,
        error_code: isBytevc2Only ? 'STATION_L1_CODEC_BYTEVC2_UNSUPPORTED' : null,
        error: hasValidOutput
          ? null
          : (fallbackUrl
              ? 'Follow fallback_api'
              : (isBytevc2Only
                  ? '官方暂仅提供 ByteVC2 自研格式，暂未开放通用片源'
                  : 'No compatible streams extracted from official response'))
      });
    },

    parseWebPlayerHtml: function(html, seriesId, vid, episodeNum) {
      try {
        if (!html || typeof html !== 'string') return JSON.stringify({ code: -1, error: 'Empty HTML' });
        if (html.includes('"protectedPlayback":true')) {
          return JSON.stringify({ code: -2, error: 'PREVIEW_ONLY' });
        }
        const match = html.match(/"contentUrl"\s*:\s*"(https:\/\/hongguoduanju\.com\/video\/public\/[^"]+)"/);
        if (!match || !match[1]) {
          return JSON.stringify({ code: -1, error: 'No public contentUrl found in HTML' });
        }
        const url = match[1].replace(/\\u0026/g, '&');
        return JSON.stringify({
          code: 0,
          series_id: String(seriesId),
          vid: String(vid),
          episode: Number(episodeNum),
          default_quality: '360P',
          streams: { '360P': url, '1080P': url, '720P': url, '480P': url },
          content_key_hex: null,
          kid: null,
          ttl_seconds: 7200,
          version: ENGINE_VERSION
        });
      } catch (e) {
        return JSON.stringify({ code: -1, error: e.message });
      }
    },

    buildSearchRequest: function(keyword, identity, page) {
      if (typeof identity === 'string') {
        try { identity = JSON.parse(identity); } catch (_) { identity = {}; }
      }
      const pg = Math.max(1, Math.min(50, Number(page) || 1));
      const device = {
        ...DEVICE_BASE,
        version_code: '72232',
        version_name: '7.2.2.32',
        manifest_version_code: '72232',
        update_version_code: '72232',
        pv_player: '72232',
        iid: String((identity && (identity.iid || identity.install_id || identity.installId)) || ''),
        device_id: String((identity && (identity.device_id || identity.deviceId)) || ''),
        cdid: String((identity && identity.cdid) || '')
      };
      const khronos = Math.floor(Date.now() / 1000);
      const ticketBase = Date.now();
      const base = {
        ...device,
        query: String(keyword || '').trim().slice(0, 80),
        count: '20',
        tab_type: '11',
        bookshelf_search_plan: '4',
        use_correct: 'true',
        user_is_login: '0',
        offset: String((pg - 1) * 20)
      };
      const searchApi = 'https://api5-normal-sinfonlinea.fqnovel.com/reading/bookapi/search/tab/v';
      const searchUa = 'com.phoenix.read/72232 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3)';
      let requestTicket = ticketBase;
      let query = '';
      let url = '';
      for (let n = 0; n < 128; n += 1) {
        requestTicket = ticketBase + n;
        query = pythonUrlEncode({ ...base, ts: String(khronos), _rticket: String(requestTicket) });
        url = `${searchApi}?${query}`;
        if (branchOf(url, null, khronos) === 0) break;
        if (n === 127) throw new Error('Failed to find valid search signature offset');
      }
      const random = Math.floor(Math.random() * 65536);
      const headers = {
        'User-Agent': searchUa,
        'Accept': 'application/json; charset=utf-8,application/x-protobuf',
        'x-ss-req-ticket': String(requestTicket),
        'x-tt-request-tag': 't=0;n=0',
        'sdk-version': '2',
        'passport-sdk-version': '50561',
        'x-xs-from-web': '0',
        'x-khronos': String(khronos),
        'x-ladon': be32(khronos).toString('base64'),
        'x-argus': le32(khronos).toString('base64'),
        'x-gorgon': xGorgon(query, null, khronos, random),
        'x-helios': helios(khronos),
        'x-medusa': buildMedusa(url, null, khronos, device),
        'x-tt-dt': ''
      };
      if (identity && identity.cookie) headers['Cookie'] = identity.cookie;
      return JSON.stringify({ url, method: 'GET', headers });
    },

    parseSearchResponse: function(responseInput, targetTitle) {
      function preserveLargeInts(raw, fields) {
        if (typeof raw !== 'string') return raw;
        const names = (fields || []).map(f => String(f).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|');
        if (!names) return raw;
        const pattern = new RegExp(`("(?:${names})"\\s*:\\s*)(-?\\d{16,})(?=\\s*[,}\\]])`, 'g');
        return raw.replace(pattern, '$1"$2"');
      }
      let data;
      try {
        if (typeof responseInput === 'string') {
          const normalizedRaw = preserveLargeInts(responseInput, [
            'book_id', 'series_id', 'video_id', 'vid', 'first_chapter_item_id', 'episode_id', 'item_id'
          ]);
          data = JSON.parse(normalizedRaw);
        } else {
          data = responseInput;
        }
      } catch (e) {
        return JSON.stringify({ code: -1, error: 'Search JSON parse error: ' + e.message });
      }
      const tabs = Array.isArray(data && data.search_tabs) ? data.search_tabs : [];
      const rawNodes = [];
      for (const tab of tabs) {
        if (Array.isArray(tab && tab.data)) rawNodes.push(...tab.data);
      }
      if (Array.isArray(data && data.data)) rawNodes.push(...data.data);

      const candidates = [];
      const seenIds = new Set();
      const collectItem = (item) => {
        if (!item || typeof item !== 'object') return;
        const sid = String(item.series_id || item.book_id || '').trim();
        if (!/^\d{10,30}$/.test(sid) || sid === '0') return;
        const rawTitle = String(
          item.book_name ||
          item.title ||
          (item.search_high_light && item.search_high_light.title && item.search_high_light.title.text) ||
          ''
        ).trim();
        const firstEpVid = String(
          item.first_chapter_item_id ||
          item.video_id ||
          item.vid ||
          ''
        ).trim();
        if (!seenIds.has(sid)) {
          seenIds.add(sid);
          candidates.push({
            series_id: sid,
            title: rawTitle,
            first_ep_vid: /^\d{5,30}$/.test(firstEpVid) ? firstEpVid : ''
          });
        }
      };

      for (const node of rawNodes) {
        if (!node || typeof node !== 'object') continue;
        if (Array.isArray(node.book_data)) {
          for (const b of node.book_data) collectItem(b);
        }
        collectItem(node);
      }

      if (candidates.length === 0) {
        return JSON.stringify({ code: -1, error: 'No matching series_id found in search results', version: ENGINE_VERSION });
      }

      const normTitle = (s) => String(s || '')
        .toLowerCase()
        .replace(/[\s\-_：:，,。！？!?.·()（）【】[\]《》“”"'`]/g, '');
      const targetRaw = String(targetTitle || '').trim();
      const targetNorm = normTitle(targetRaw);

      let chosen = null;
      if (targetRaw) {
        chosen = candidates.find(c => c.title === targetRaw);
      }
      if (!chosen && targetNorm) {
        chosen = candidates.find(c => normTitle(c.title) === targetNorm);
      }
      if (!chosen && targetNorm) {
        chosen = candidates.find(c => {
          const cn = normTitle(c.title);
          return cn && (cn.includes(targetNorm) || targetNorm.includes(cn));
        });
      }
      if (!chosen) {
        chosen = candidates[0];
      }

      return JSON.stringify({
        code: 0,
        series_id: chosen.series_id,
        title: chosen.title,
        first_ep_vid: chosen.first_ep_vid,
        candidates: candidates.slice(0, 5),
        version: ENGINE_VERSION
      });
    }
  };


  // --- 6. V5 Playback Runtime & Pure-JS Crypto Shim (2026.11.17) ---
  (function() {
    var V5_PRIMARY_URL = 'https://api5-normal-sinfonlinea.fqnovel.com/novel/player/multi_video_model/player/v1';
    var V5_BACKUP_URL = 'https://api5-normal-sinfonlineb.fqnovel.com/novel/player/multi_video_model/player/v1';
    var V5_UA = 'com.phoenix.read/73932 (Linux; U; Android 12; zh_CN_#Hans; PGT-AN10; Build/V417IR;tt-ok/3.12.13.20)';

    function toU8(v) {
      if (v instanceof Uint8Array) return v;
      if (typeof v === 'string') return utf8Encode(v);
      return new Uint8Array(v || 0);
    }

    // Pure-JS SHA-256
    var SHA256_K = new Uint32Array([
      0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,
      0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,
      0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,
      0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,
      0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,
      0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,
      0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,
      0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2
    ]);
    function sha256Bytes(input) {
      var data = toU8(input);
      var l = data.length;
      var padLen = ((l + 9 + 63) >> 6) << 6;
      var buf = new Uint8Array(padLen);
      buf.set(data, 0);
      buf[l] = 0x80;
      var bitHi = Math.floor((l * 8) / 0x100000000);
      var bitLo = (l * 8) >>> 0;
      buf[padLen - 8] = (bitHi >>> 24) & 255;
      buf[padLen - 7] = (bitHi >>> 16) & 255;
      buf[padLen - 6] = (bitHi >>> 8) & 255;
      buf[padLen - 5] = bitHi & 255;
      buf[padLen - 4] = (bitLo >>> 24) & 255;
      buf[padLen - 3] = (bitLo >>> 16) & 255;
      buf[padLen - 2] = (bitLo >>> 8) & 255;
      buf[padLen - 1] = bitLo & 255;

      var H = new Uint32Array([
        0x6a09e667,0xbb67ae85,0x3c6ef372,0xa54ff53a,
        0x510e527f,0x9b05688c,0x1f83d9ab,0x5be0cd19
      ]);
      var w = new Uint32Array(64);
      for (var off = 0; off < padLen; off += 64) {
        for (var i = 0; i < 16; i++) {
          var j = off + i * 4;
          w[i] = ((buf[j] << 24) | (buf[j + 1] << 16) | (buf[j + 2] << 8) | buf[j + 3]) >>> 0;
        }
        for (var i = 16; i < 64; i++) {
          var s0 = ((w[i - 15] >>> 7) | (w[i - 15] << 25)) ^ ((w[i - 15] >>> 18) | (w[i - 15] << 14)) ^ (w[i - 15] >>> 3);
          var s1 = ((w[i - 2] >>> 17) | (w[i - 2] << 15)) ^ ((w[i - 2] >>> 19) | (w[i - 2] << 13)) ^ (w[i - 2] >>> 10);
          w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
        }
        var a = H[0], b = H[1], c = H[2], d = H[3], e = H[4], f = H[5], g = H[6], h = H[7];
        for (var i = 0; i < 64; i++) {
          var S1 = ((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7));
          var ch = (e & f) ^ ((~e) & g);
          var t1 = (h + S1 + ch + SHA256_K[i] + w[i]) >>> 0;
          var S0 = ((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10));
          var maj = (a & b) ^ (a & c) ^ (b & c);
          var t2 = (S0 + maj) >>> 0;
          h = g; g = f; f = e; e = (d + t1) >>> 0; d = c; c = b; b = a; a = (t1 + t2) >>> 0;
        }
        H[0] = (H[0] + a) >>> 0; H[1] = (H[1] + b) >>> 0; H[2] = (H[2] + c) >>> 0; H[3] = (H[3] + d) >>> 0;
        H[4] = (H[4] + e) >>> 0; H[5] = (H[5] + f) >>> 0; H[6] = (H[6] + g) >>> 0; H[7] = (H[7] + h) >>> 0;
      }
      var out = new Uint8Array(32);
      for (var i = 0; i < 8; i++) {
        out[i * 4] = (H[i] >>> 24) & 255;
        out[i * 4 + 1] = (H[i] >>> 16) & 255;
        out[i * 4 + 2] = (H[i] >>> 8) & 255;
        out[i * 4 + 3] = H[i] & 255;
      }
      return out;
    }

    // Pure-JS AES-128-CBC (PKCS7 padding)
    var AES_SBOX = new Uint8Array([
      0x63,0x7c,0x77,0x7b,0xf2,0x6b,0x6f,0xc5,0x30,0x01,0x67,0x2b,0xfe,0xd7,0xab,0x76,
      0xca,0x82,0xc9,0x7d,0xfa,0x59,0x47,0xf0,0xad,0xd4,0xa2,0xaf,0x9c,0xa4,0x72,0xc0,
      0xb7,0xfd,0x93,0x26,0x36,0x3f,0xf7,0xcc,0x34,0xa5,0xe5,0xf1,0x71,0xd8,0x31,0x15,
      0x04,0xc7,0x23,0xc3,0x18,0x96,0x05,0x9a,0x07,0x12,0x80,0xe2,0xeb,0x27,0xb2,0x75,
      0x09,0x83,0x2c,0x1a,0x1b,0x6e,0x5a,0xa0,0x52,0x3b,0xd6,0xb3,0x29,0xe3,0x2f,0x84,
      0x53,0xd1,0x00,0xed,0x20,0xfc,0xb1,0x5b,0x6a,0xcb,0xbe,0x39,0x4a,0x4c,0x58,0xcf,
      0xd0,0xef,0xaa,0xfb,0x43,0x4d,0x33,0x85,0x45,0xf9,0x02,0x7f,0x50,0x3c,0x9f,0xa8,
      0x51,0xa3,0x40,0x8f,0x92,0x9d,0x38,0xf5,0xbc,0xb6,0xda,0x21,0x10,0xff,0xf3,0xd2,
      0xcd,0x0c,0x13,0xec,0x5f,0x97,0x44,0x17,0xc4,0xa7,0x7e,0x3d,0x64,0x5d,0x19,0x73,
      0x60,0x81,0x4f,0xdc,0x22,0x2a,0x90,0x88,0x46,0xee,0xb8,0x14,0xde,0x5e,0x0b,0xdb,
      0xe0,0x32,0x3a,0x0a,0x49,0x06,0x24,0x5c,0xc2,0xd3,0xac,0x62,0x91,0x95,0xe4,0x79,
      0xe7,0xc8,0x37,0x6d,0x8d,0xd5,0x4e,0xa9,0x6c,0x56,0xf4,0xea,0x65,0x7a,0xae,0x08,
      0xba,0x78,0x25,0x2e,0x1c,0xa6,0xb4,0xc6,0xe8,0xdd,0x74,0x1f,0x4b,0xbd,0x8b,0x8a,
      0x70,0x3e,0xb5,0x66,0x48,0x03,0xf6,0x0e,0x61,0x35,0x57,0xb9,0x86,0xc1,0x1d,0x9e,
      0xe1,0xf8,0x98,0x11,0x69,0xd9,0x8e,0x94,0x9b,0x1e,0x87,0xe9,0xce,0x55,0x28,0xdf,
      0x8c,0xa1,0x89,0x0d,0xbf,0xe6,0x42,0x68,0x41,0x99,0x2d,0x0f,0xb0,0x54,0xbb,0x16
    ]);
    var AES_RCON = [0x01,0x02,0x04,0x08,0x10,0x20,0x40,0x80,0x1b,0x36];
    function xtime(x) { return ((x << 1) ^ ((x & 0x80) ? 0x1b : 0)) & 255; }
    function aesExpandKey(key) {
      var rk = new Uint8Array(176);
      rk.set(key.subarray(0, 16), 0);
      for (var i = 16, r = 0; i < 176; ) {
        var t0 = rk[i - 4], t1 = rk[i - 3], t2 = rk[i - 2], t3 = rk[i - 1];
        if (i % 16 === 0) {
          var tmp = AES_SBOX[t1] ^ AES_RCON[r++];
          t1 = AES_SBOX[t2]; t2 = AES_SBOX[t3]; t3 = AES_SBOX[t0]; t0 = tmp;
        }
        rk[i] = rk[i - 16] ^ t0; rk[i + 1] = rk[i - 15] ^ t1;
        rk[i + 2] = rk[i - 14] ^ t2; rk[i + 3] = rk[i - 13] ^ t3;
        i += 4;
      }
      return rk;
    }
    function aesEncryptBlock(s, rk) {
      for (var i = 0; i < 16; i++) s[i] ^= rk[i];
      for (var round = 1; round <= 10; round++) {
        for (var i = 0; i < 16; i++) s[i] = AES_SBOX[s[i]];
        var t = s[1]; s[1] = s[5]; s[5] = s[9]; s[9] = s[13]; s[13] = t;
        t = s[2]; s[2] = s[10]; s[10] = t; t = s[6]; s[6] = s[14]; s[14] = t;
        t = s[15]; s[15] = s[11]; s[11] = s[7]; s[7] = s[3]; s[3] = t;
        if (round < 10) {
          for (var c = 0; c < 16; c += 4) {
            var a0 = s[c], a1 = s[c + 1], a2 = s[c + 2], a3 = s[c + 3];
            var u = a0 ^ a1 ^ a2 ^ a3;
            s[c] = a0 ^ u ^ xtime(a0 ^ a1);
            s[c + 1] = a1 ^ u ^ xtime(a1 ^ a2);
            s[c + 2] = a2 ^ u ^ xtime(a2 ^ a3);
            s[c + 3] = a3 ^ u ^ xtime(a3 ^ a0);
          }
        }
        var ro = round * 16;
        for (var i = 0; i < 16; i++) s[i] ^= rk[ro + i];
      }
    }
    function aesCbcEncrypt(key, iv, data) {
      var rk = aesExpandKey(toU8(key));
      var ivU8 = toU8(iv);
      var src = toU8(data);
      var pad = 16 - (src.length % 16);
      var total = src.length + pad;
      var out = new Uint8Array(total);
      var prev = new Uint8Array(16);
      prev.set(ivU8.subarray(0, 16), 0);
      var block = new Uint8Array(16);
      for (var off = 0; off < total; off += 16) {
        for (var i = 0; i < 16; i++) {
          var b = (off + i < src.length) ? src[off + i] : pad;
          block[i] = b ^ prev[i];
        }
        aesEncryptBlock(block, rk);
        out.set(block, off);
        prev.set(block, 0);
      }
      return out;
    }

    var v5Host = {
      utf8Encode: function(s) { return utf8Encode(s); },
      utf8Decode: function(b) { return utf8Decode(toU8(b)); },
      hexEncode: function(b) {
        var u = toU8(b), out = '';
        for (var i = 0; i < u.length; i++) out += (u[i] < 16 ? '0' : '') + u[i].toString(16);
        return out;
      },
      hexDecode: function(s) {
        var clean = String(s || '').trim();
        var out = new Uint8Array(clean.length >> 1);
        for (var i = 0; i < out.length; i++) out[i] = parseInt(clean.substr(i * 2, 2), 16) & 255;
        return out;
      },
      base64Encode: function(b) {
        return global.Buffer.from(toU8(b)).toString('base64');
      },
      base64Decode: function(s) {
        return new Uint8Array(global.Buffer.from(String(s || ''), 'base64'));
      },
      md5: function(b) {
        return new Uint8Array(global.Buffer.from(md5Hex(global.Buffer.from(toU8(b))), 'hex'));
      },
      sha256: function(b) { return sha256Bytes(b); },
      randomBytes: function(n) {
        var out = new Uint8Array(n);
        if (typeof crypto !== 'undefined' && crypto && typeof crypto.getRandomValues === 'function') {
          crypto.getRandomValues(out);
        } else {
          for (var i = 0; i < n; i++) out[i] = (Math.random() * 256) | 0;
        }
        return out;
      },
      aesCbcEncrypt: aesCbcEncrypt,
      cacheGet: function() { return null; },
      cacheSet: function() {},
      source: 'hongguo'
    };

    var __v5 = (function(host) {
      var module = { exports: {} };
const siteBaseUrl = "https://hongguoduanju.com";
const appBaseUrl = "https://api5-normal-sinfonlineb.fqnovel.com";
const playbackBaseUrl = "https://api5-normal-sinfonlinea.fqnovel.com";
const playbackUserAgent = "com.phoenix.read/73932 (Linux; U; Android 12; zh_CN_#Hans; PGT-AN10; Build/V417IR;tt-ok/3.12.13.20)";
const appUserAgent = "com.phoenix.read/73532 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3; Cronet/TTNetVersion:04657795 2026-01-23 QuicVersion:c67e9834 2025-09-08)";
const webUserAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_7 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.6 Mobile/15E148 Safari/604.1";
const deviceRegisterUrl = "https://log.snssdk.com/service/2/device_register/";
const mediaReferer = "https://novel.snssdk.com/";
const responseLimit = 20 * 1024 * 1024;
const cencScheme = "hongguo-cenc://";
const audioScheme = "hongguo-audio://";
const bookPrefix = "book-";
const legacySeriesPrefix = "hg-series-v1:";
const tagPrefix = "tag:";
const tagPattern = /^tag:cate_[0-9]{1,9}$/;
const numericIdPattern = /^[0-9]{1,32}$/;
const rankingMetricPattern = /^[0-9]+(?:\.[0-9]+)?[万亿]?热度$/;
const seasonSuffixPattern = /第\s*([0-9零〇一二两兩三四五六七八九十百]+)\s*([季部])[\p{P}\s]*$/u;
const secondMs = 1000;
const minuteMs = 60 * secondMs;
const danmakuMaxDurationMs = 24 * 60 * minuteMs;
const defaultMaxPages = 50;
const deviceRotations = 3;
const registerPauseMs = 10 * minuteMs;
const appRequestTimeoutMs = 20 * secondMs;
const searchTimeoutMs = 40 * secondMs;
const searchPageTimeoutMs = 12 * secondMs;
const searchSeasonTimeoutMs = 25 * secondMs;
const audioSearchTimeoutMs = 10 * secondMs;
const suggestionTimeoutMs = 5 * secondMs;
const seasonTimeoutMs = 25 * secondMs;
const rankingTimeoutMs = 18 * secondMs;
const searchPageSize = 10;
const searchNameCount = 50;
const suggestionLimit = 10;
const seasonLimit = 200;
const searchSeasonQueries = 32;
const seriesSeasonLimit = 60;
const tagPageSize = 12;
const cellPageSize = 6;
const audioSearchSize = 10;
const doubleColumnShowType = "506";
const searchSeriesTab = "29";
const audioSearchTab = "2";
const tagPanelCategory = "5000";

const paths = {
  videoDetail: "/novel/player/video_detail/v1/",
  videoModel: "/novel/player/multi_video_model/player/v1",
  landpage: "/reading/distribution/category/landpage/v/",
  seriesPack: "/reading/distribution/book_pack_fields/inner_feed_detail/v1/",
  searchTab: "/reading/bookapi/search/tab/v/",
  tagLanding: "/reading/bookapi/new_category/landing/v/",
  bookmallTab: "/reading/bookapi/bookmall/tab/v1/",
  bookmallCellChange: "/reading/bookapi/bookmall/cell/change/v1/",
  audioDetail: "/reading/bookapi/detail/v1/",
  audioTone: "/reading/bookapi/audio/toneinfo/",
  audioDirectory: "/reading/bookapi/directory/all_items/v1/",
  audioPlayInfo: "/reading/reader/audio/playinfo/",
  audioSearch: "/reading/bookapi/search/tab/v1/",
};

const genres = [
  { key: "short_play", scene: "default", name: "真人剧" },
  { key: "comic_series", scene: "comic_series", name: "漫剧" },
  { key: "ai_series", scene: "ai_series", name: "AI剧" },
];

const audioCategories = [
  { key: "listen", tab: "5", name: "听书" },
  { key: "novel", tab: "2", name: "小说" },
];

const recommendationFeeds = [
  { key: "home_feed", tabType: "16", bottomTab: "7" },
  { key: "find_drama", tabType: "8", bottomTab: "" },
];

const rankingBoards = {
  "hongguo-hot": { path: "hot-drama", upstreamKey: "hongguo" },
  "hongguo-real": { path: "hot-real-drama", upstreamKey: "real" },
  "hongguo-comic": { path: "hot-comic-drama", upstreamKey: "comic" },
  "hongguo-ai": { path: "hot-ai-drama", upstreamKey: "ai" },
};

function failure(text, flags) {
  const error = new Error(text);
  if (flags) {
    Object.assign(error, flags);
  }
  return error;
}

function message(error) {
  return error !== null && typeof error === "object" && error.message !== undefined ? String(error.message) : String(error);
}

function joinErrors(...errors) {
  return new Error(errors.filter((error) => error).map(message).join("\n"));
}

function isRecord(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function isEmptyRecord(value) {
  return !isRecord(value) || Object.keys(value).length === 0;
}

function numericId(value) {
  return typeof value === "string" && numericIdPattern.test(value);
}

function mapString(row, ...keys) {
  if (!isRecord(row)) {
    return "";
  }
  for (const key of keys) {
    const value = row[key];
    if (typeof value === "string") {
      const trimmed = value.trim();
      if (trimmed !== "") {
        return trimmed;
      }
    } else if (typeof value === "boolean" || typeof value === "number") {
      return String(value);
    }
  }
  return "";
}

function mapStringList(row, ...keys) {
  const found = [];
  const add = (value) => {
    value = value.trim();
    if (value !== "" && !found.includes(value)) {
      found.push(value);
    }
  };
  if (!isRecord(row)) {
    return found;
  }
  for (const key of keys) {
    const value = row[key];
    if (typeof value === "string") {
      value.split(/[,/，、]/).forEach(add);
    } else if (Array.isArray(value)) {
      for (const item of value) {
        if (isRecord(item)) {
          add(mapString(item, "name", "title", "label", "tag"));
        } else if (item !== null && item !== undefined) {
          add(String(item));
        }
      }
    }
  }
  return found;
}

function firstNonEmpty(...values) {
  for (const value of values) {
    if (typeof value === "string" && value.trim() !== "") {
      return value.trim();
    }
  }
  return "";
}

function nested(value, ...keys) {
  let current = isRecord(value) ? value : null;
  for (const key of keys) {
    if (current === null) {
      break;
    }
    current = isRecord(current[key]) ? current[key] : null;
  }
  return current === null ? {} : current;
}

function anyList(value) {
  if (Array.isArray(value)) {
    return value;
  }
  if (isRecord(value)) {
    for (const key of ["list", "items", "data"]) {
      const found = anyList(value[key]);
      if (found.length > 0) {
        return found;
      }
    }
  }
  return [];
}

function parseInteger(text) {
  return typeof text === "string" && /^[+-]?\d+$/.test(text) ? parseInt(text, 10) : NaN;
}

function parseNumber(text) {
  return typeof text === "string" && /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(text) ? Number(text) : NaN;
}

function runeCount(text) {
  return Array.from(text).length;
}

function truncate(text, limit) {
  const trimmed = text.trim();
  const characters = Array.from(trimmed);
  return characters.length <= limit ? trimmed : characters.slice(0, limit).join("") + "...";
}

function displayTitle(drama) {
  if (typeof drama.title === "string" && drama.title.trim() !== "") {
    return drama.title;
  }
  if (typeof drama.name === "string" && drama.name.trim() !== "") {
    return drama.name;
  }
  return "短剧";
}

function stableSort(list, less) {
  return list
    .map((value, index) => ({ value, index }))
    .sort((left, right) => (less(left.value, right.value) ? -1 : less(right.value, left.value) ? 1 : left.index - right.index))
    .map((entry) => entry.value);
}

function cacheRead(key) {
  const raw = host.cacheGet(key);
  return raw === null ? null : JSON.parse(raw);
}

function cacheWrite(key, value, ttlMs) {
  host.cacheSet(key, JSON.stringify(value), ttlMs);
}

function parseJson(text) {
  return JSON.parse(host.preserveIntegers(text));
}

function pad2(value) {
  return value < 10 ? "0" + value : String(value);
}

function chinaDate(ms) {
  const date = new Date(ms + 8 * 60 * minuteMs);
  return date.getUTCFullYear() + "-" + pad2(date.getUTCMonth() + 1) + "-" + pad2(date.getUTCDate());
}

function timestampDate(value) {
  let stamp = parseInteger(String(value).trim());
  if (!(stamp > 0)) {
    return "";
  }
  if (stamp > 100000000000) {
    stamp = Math.trunc(stamp / 1000);
  }
  const date = chinaDate(stamp * secondMs);
  const year = parseInt(date.slice(0, 4), 10);
  return year < 2000 || year > 2100 ? "" : date;
}

function validDate(year, month, day) {
  const date = new Date(Date.UTC(year, month - 1, day));
  return date.getUTCFullYear() === year && date.getUTCMonth() === month - 1 && date.getUTCDate() === day;
}

function normalizeDate(text) {
  const matches = String(text).trim().match(/\d{4}-\d{1,2}-\d{1,2}/g) || [];
  for (const match of matches) {
    const [year, month, day] = match.split("-").map((part) => parseInt(part, 10));
    if (year >= 2000 && year <= 2100 && month >= 1 && month <= 12 && day >= 1 && day <= 31) {
      return year + "-" + pad2(month) + "-" + pad2(day);
    }
  }
  return "";
}

function parseTime(text) {
  return typeof text === "string" ? Date.parse(text.replace(/(\.\d{3})\d+/, "$1")) : NaN;
}

function releaseStatusFromRemark(remark) {
  if (remark.includes("未完结") || remark.includes("更新至") || remark.includes("连载")) {
    return "ongoing";
  }
  if (/(?:全\s*\d+\s*集|\d+\s*集全|已完结|大结局)/.test(remark) || remark.includes("完结")) {
    return "finished";
  }
  return "unknown";
}

function nativeScore(score) {
  const trimmed = String(score || "").trim().replace(/^评分/, "").replace(/分$/, "").trim();
  const value = parseNumber(trimmed);
  return value > 0 && value <= 10 ? value.toFixed(1) : "";
}

function parseAddress(raw) {
  try {
    return host.parseUrl(raw);
  } catch (error) {
    return null;
  }
}

function httpAddress(raw) {
  const parsed = parseAddress(String(raw).trim());
  return parsed !== null && (parsed.scheme === "http" || parsed.scheme === "https") && parsed.hostname !== "" && !parsed.userInfo;
}

function coverAddress(...values) {
  for (let value of values) {
    value = typeof value === "string" ? value.trim() : "";
    if (value === "" || value.length > 8192) {
      continue;
    }
    if (value.startsWith("//")) {
      value = "https:" + value;
    }
    if (httpAddress(value)) {
      return value;
    }
  }
  return "";
}

function coverPathFromAny(value) {
  if (typeof value === "string") {
    const trimmed = value.trim();
    if (trimmed === "") {
      return "";
    }
    if (trimmed.startsWith("//")) {
      return "https:" + trimmed;
    }
    if (trimmed.startsWith("/api/ui/image")) {
      const parsed = parseAddress(trimmed);
      const nestedUrl = parsed === null ? "" : queryValue(parsed.query, "url").trim();
      if (nestedUrl !== "") {
        return nestedUrl;
      }
    }
    const parsed = parseAddress(trimmed);
    if (parsed !== null && parsed.scheme !== "") {
      return trimmed;
    }
    return trimmed.replace(/^\/+/, "");
  }
  if (isRecord(value)) {
    for (const key of ["url", "src", "path", "cover", "coverUrl", "cover_url", "image", "pic", "poster"]) {
      const found = coverPathFromAny(value[key]);
      if (found !== "") {
        return found;
      }
    }
  } else if (Array.isArray(value)) {
    for (const entry of value) {
      const found = coverPathFromAny(entry);
      if (found !== "") {
        return found;
      }
    }
  }
  return "";
}

function decodeQueryComponent(text) {
  try {
    return decodeURIComponent(text.replace(/\+/g, " "));
  } catch (error) {
    return null;
  }
}

function queryValue(query, name) {
  for (const part of String(query || "").split("&")) {
    if (part === "") {
      continue;
    }
    const separator = part.indexOf("=");
    const key = decodeQueryComponent(separator < 0 ? part : part.slice(0, separator));
    if (key === name) {
      const value = decodeQueryComponent(separator < 0 ? "" : part.slice(separator + 1));
      return value === null ? "" : value;
    }
  }
  return "";
}

function queryEscape(text) {
  return encodeURIComponent(text)
    .replace(/[!'()*]/g, (character) => "%" + character.charCodeAt(0).toString(16).toUpperCase())
    .replace(/%20/g, "+");
}

function encodeQuery(params) {
  return Object.keys(params)
    .sort()
    .map((key) => queryEscape(key) + "=" + queryEscape(String(params[key])))
    .join("&");
}

function htmlUnescape(text) {
  const named = { amp: "&", lt: "<", gt: ">", quot: '"', apos: "'", nbsp: "\u00a0" };
  return text.replace(/&(#[xX][0-9a-fA-F]+|#[0-9]+|[a-zA-Z]+);/g, (entity, body) => {
    if (body[0] === "#") {
      const code = body[1] === "x" || body[1] === "X" ? parseInt(body.slice(2), 16) : parseInt(body.slice(1), 10);
      return code > 0 && code <= 0x10ffff ? String.fromCodePoint(code) : entity;
    }
    return Object.prototype.hasOwnProperty.call(named, body) ? named[body] : entity;
  });
}

function extractAttr(block, name) {
  const match = new RegExp("\\b" + name.replace(/[.*+?^${}()|[\]\\-]/g, "\\$&") + "\\s*=\\s*[\"']([^\"']+)[\"']", "i").exec(block);
  return match ? htmlUnescape(match[1]).trim() : "";
}

function searchText(text) {
  const normalized = text.normalize("NFKC").replace(/[\s\p{P}]/gu, "").toLowerCase();
  return normalized === "" ? text.trim().toLowerCase() : normalized;
}

function searchKeyword(keyword) {
  keyword = String(keyword).trim().normalize("NFKC");
  if (keyword === "" || runeCount(keyword) > 80 || /\p{Cc}/u.test(keyword)) {
    throw new Error("请输入 1 至 80 个字符的搜索词");
  }
  return keyword;
}

function splitDramaId(id) {
  const trimmed = String(id || "").trim();
  const separator = trimmed.indexOf(":");
  if (separator < 0) {
    return ["", ""];
  }
  return [trimmed.slice(0, separator).trim().toLowerCase(), trimmed.slice(separator + 1).trim()];
}

function concatBytes(...parts) {
  let length = 0;
  for (const part of parts) {
    length += part.length;
  }
  const out = new Uint8Array(length);
  let offset = 0;
  for (const part of parts) {
    for (let index = 0; index < part.length; index++) {
      out[offset++] = part[index];
    }
  }
  return out;
}

function pad16(data) {
  const padding = 16 - (data.length % 16);
  const out = new Uint8Array(data.length + padding);
  for (let index = 0; index < out.length; index++) {
    out[index] = index < data.length ? data[index] : padding;
  }
  return out;
}

function sliceBytes(data, start, end) {
  const out = [];
  for (let index = start; index < end; index++) {
    out.push(data[index]);
  }
  return out;
}

function appendUvarint(out, value) {
  while (value >= 128) {
    out.push((value % 128) | 128);
    value = Math.floor(value / 128);
  }
  out.push(value);
}

function varintField(out, field, value) {
  appendUvarint(out, field * 8);
  appendUvarint(out, value);
}

function bytesField(out, field, value) {
  appendUvarint(out, field * 8 + 2);
  appendUvarint(out, value.length);
  for (let index = 0; index < value.length; index++) {
    out.push(value[index]);
  }
}

function u32le(data, offset) {
  return (data[offset] | (data[offset + 1] << 8) | (data[offset + 2] << 16) | (data[offset + 3] << 24)) >>> 0;
}

function rotl32(value, bits) {
  bits &= 31;
  return bits === 0 ? value >>> 0 : ((value << bits) | (value >>> (32 - bits))) >>> 0;
}

const mask64 = (1n << 64n) - 1n;

function readU64(data, offset) {
  return BigInt(u32le(data, offset)) | (BigInt(u32le(data, offset + 4)) << 32n);
}

function writeU64(data, offset, value) {
  const low = Number(value & 0xffffffffn);
  const high = Number(value >> 32n);
  for (let index = 0; index < 4; index++) {
    data[offset + index] = (low >>> (8 * index)) & 255;
    data[offset + 4 + index] = (high >>> (8 * index)) & 255;
  }
}

function rotl64(value, bits) {
  const shift = ((bits % 64) + 64) % 64;
  return shift === 0 ? value : ((value << BigInt(shift)) | (value >> BigInt(64 - shift))) & mask64;
}

function rotl8(value, bits) {
  return ((value << bits) | (value >>> (8 - bits))) & 255;
}

function reverse8(value) {
  let out = 0;
  for (let bit = 0; bit < 8; bit++) {
    out = (out << 1) | ((value >>> bit) & 1);
  }
  return out;
}

function popCount(value) {
  let count = 0;
  for (; value > 0; value >>>= 1) {
    count += value & 1;
  }
  return count;
}

function sm3(input) {
  const length = input.length;
  const blocks = Math.ceil((length + 9) / 64);
  const data = new Uint8Array(blocks * 64);
  for (let index = 0; index < length; index++) {
    data[index] = input[index];
  }
  data[length] = 0x80;
  const bits = length * 8;
  const high = Math.floor(bits / 0x100000000);
  const low = bits >>> 0;
  for (let index = 0; index < 4; index++) {
    data[data.length - 8 + index] = (high >>> (24 - 8 * index)) & 255;
    data[data.length - 4 + index] = (low >>> (24 - 8 * index)) & 255;
  }
  const state = [0x7380166f, 0x4914b2b9, 0x172442d7, 0xda8a0600, 0xa96f30bc, 0x163138aa, 0xe38dee4d, 0xb0fb0e4e];
  const words = new Array(68);
  for (let offset = 0; offset < data.length; offset += 64) {
    for (let index = 0; index < 16; index++) {
      const at = offset + index * 4;
      words[index] = ((data[at] << 24) | (data[at + 1] << 16) | (data[at + 2] << 8) | data[at + 3]) >>> 0;
    }
    for (let index = 16; index < 68; index++) {
      const value = (words[index - 16] ^ words[index - 9] ^ rotl32(words[index - 3], 15)) >>> 0;
      words[index] = (value ^ rotl32(value, 15) ^ rotl32(value, 23) ^ rotl32(words[index - 13], 7) ^ words[index - 6]) >>> 0;
    }
    let [a, b, c, d, e, f, g, h] = state;
    for (let index = 0; index < 64; index++) {
      const early = index < 16;
      const constant = early ? 0x79cc4519 : 0x7a879d8a;
      const ff = (early ? a ^ b ^ c : (a & b) | (a & c) | (b & c)) >>> 0;
      const gg = (early ? e ^ f ^ g : (e & f) | (~e & g)) >>> 0;
      const rotated = rotl32(a, 12);
      const ss1 = rotl32((rotated + e + rotl32(constant, index)) >>> 0, 7);
      const tt1 = (ff + d + ((ss1 ^ rotated) >>> 0) + ((words[index] ^ words[index + 4]) >>> 0)) >>> 0;
      const tt2 = (gg + h + ss1 + words[index]) >>> 0;
      d = c;
      c = rotl32(b, 9);
      b = a;
      a = tt1;
      h = g;
      g = rotl32(f, 19);
      f = e;
      e = (tt2 ^ rotl32(tt2, 9) ^ rotl32(tt2, 17)) >>> 0;
    }
    [a, b, c, d, e, f, g, h].forEach((value, index) => {
      state[index] = (state[index] ^ value) >>> 0;
    });
  }
  const out = new Uint8Array(32);
  state.forEach((value, index) => {
    for (let shift = 0; shift < 4; shift++) {
      out[index * 4 + shift] = (value >>> (24 - 8 * shift)) & 255;
    }
  });
  return out;
}

let argusMaterial = null;

function argusSetup() {
  if (argusMaterial !== null) {
    return argusMaterial;
  }
  const key = host.hexDecode("ac1adaae95a7af94a5114ab3b3a97dd80050aa0a39314c40528caec95256c28c");
  const derived = sm3(concatBytes(key, [0x3c, 0xcc, 0x56, 0x7b], key));
  const rounds = [];
  for (let index = 0; index < 4; index++) {
    rounds.push(readU64(derived, index * 8));
  }
  for (let index = 4; index < 72; index++) {
    let mixed = rotl64(rounds[index - 1], -3) ^ rounds[index - 3];
    mixed ^= rotl64(mixed, -1);
    rounds.push((~rounds[index - 4] & mask64) ^ mixed ^ ((0x3dc94c3a046d678bn >> BigInt((index - 4) % 62)) & 1n) ^ 3n);
  }
  argusMaterial = { rounds, aesKey: host.md5(sliceBytes(key, 0, 16)), iv: host.md5(sliceBytes(key, 16, 32)) };
  return argusMaterial;
}

function argusSeal(message) {
  const { rounds, aesKey, iv } = argusSetup();
  const data = pad16(message);
  for (let offset = 0; offset < data.length; offset += 16) {
    let left = readU64(data, offset);
    let right = readU64(data, offset + 8);
    for (const round of rounds) {
      const next = left ^ (rotl64(right, 1) & rotl64(right, 8)) ^ rotl64(right, 2) ^ round;
      left = right;
      right = next;
    }
    writeU64(data, offset, left);
    writeU64(data, offset + 8, right);
  }
  const xor = [0xd0, 0x4f, 0xfd, 0xff, 0xd0, 0x4f, 0xfd, 0xff];
  for (let index = 0; index < data.length; index++) {
    data[index] ^= xor[index % 8];
  }
  const reversed = Array.from(concatBytes(xor, data)).reverse();
  const container = pad16(concatBytes([0xa6, 0xe7, 0x83, 0xee, 0x70, 0x01, 0x10, 0x09, 0x18], reversed, [0x56, 0x7b]));
  return host.base64Encode(concatBytes([0x3c, 0xcc], host.aesCbcEncrypt(aesKey, iv, container)));
}

function playerArgus(query, body, timestamp, deviceId, nonce) {
  const bodyHash = body === null ? sm3(new Uint8Array(16)) : sm3(host.md5(body));
  const queryHash = sm3(host.utf8Encode(query));
  const counters = [];
  varintField(counters, 1, 1);
  varintField(counters, 2, 1);
  varintField(counters, 3, 1);
  varintField(counters, 7, 3348294860);
  const environment = [];
  bytesField(environment, 1, host.utf8Encode("25053RT47C"));
  bytesField(environment, 2, host.utf8Encode("16"));
  bytesField(environment, 3, host.utf8Encode("update_64"));
  varintField(environment, 4, 2147483648);
  const message = [];
  varintField(message, 1, 0x20200929 * 2);
  varintField(message, 2, 2);
  varintField(message, 3, u32le(nonce, 6) & 0x7fffffff);
  bytesField(message, 4, host.utf8Encode("8662"));
  bytesField(message, 5, host.utf8Encode(deviceId));
  bytesField(message, 6, host.utf8Encode("1611921764"));
  bytesField(message, 7, host.utf8Encode("7.3.5.32"));
  bytesField(message, 8, host.utf8Encode("v04.07.01-ml-android"));
  varintField(message, 9, 135135744);
  bytesField(message, 10, new Uint8Array(8));
  varintField(message, 11, 0);
  varintField(message, 12, timestamp * 2);
  bytesField(message, 13, sliceBytes(bodyHash, 0, 6));
  bytesField(message, 14, sliceBytes(queryHash, 0, 6));
  bytesField(message, 15, counters);
  bytesField(message, 16, []);
  bytesField(message, 20, host.utf8Encode("none"));
  varintField(message, 21, 738);
  bytesField(message, 23, environment);
  varintField(message, 25, 2);
  return argusSeal(message);
}

function commentArgus(query, timestamp, nonce) {
  const message = [];
  varintField(message, 1, 0x20200929 * 2);
  varintField(message, 2, 2);
  varintField(message, 3, u32le(nonce, 6));
  bytesField(message, 4, host.utf8Encode("3019"));
  bytesField(message, 6, host.utf8Encode("1611921764"));
  bytesField(message, 7, host.utf8Encode("6.8.1.32"));
  bytesField(message, 8, host.utf8Encode("v04.07.01-ml-android"));
  varintField(message, 9, 135135744);
  bytesField(message, 10, new Uint8Array(8));
  varintField(message, 12, timestamp * 2);
  bytesField(message, 13, sliceBytes(sm3(new Uint8Array(16)), 0, 6));
  bytesField(message, 14, sliceBytes(sm3(host.utf8Encode(query)), 0, 6));
  const counters = [8, 2 + (nonce[10] % 49) * 2];
  for (const field of [2, 3, 4]) {
    appendUvarint(counters, field * 8);
    appendUvarint(counters, 1388734);
  }
  bytesField(message, 15, counters);
  bytesField(message, 20, host.utf8Encode("none"));
  varintField(message, 21, 738);
  return argusSeal(message);
}

function ladon(aid, timestamp, prefix, suffix) {
  const digest = host.utf8Encode(host.hexEncode(host.md5(concatBytes(prefix, host.utf8Encode(aid)))));
  let left = readU64(digest, 0);
  let right = readU64(digest, 8);
  const queue = [readU64(digest, 16), readU64(digest, 24)];
  const keys = [];
  for (let index = 0; index < 34; index++) {
    keys.push(left);
    const mixed = ((rotl64(right, -8) + left) & mask64) ^ BigInt(index);
    queue.push(mixed);
    left = mixed ^ rotl64(left, 3);
    right = queue.shift();
  }
  const data = pad16(host.utf8Encode(timestamp + "-1611921764-" + suffix));
  for (let offset = 0; offset < data.length; offset += 16) {
    let blockLeft = readU64(data, offset);
    let blockRight = readU64(data, offset + 8);
    for (const key of keys) {
      blockRight = key ^ ((blockLeft + rotl64(blockRight, -8)) & mask64);
      blockLeft = blockRight ^ rotl64(blockLeft, 3);
    }
    writeU64(data, offset, blockLeft);
    writeU64(data, offset + 8, blockRight);
  }
  return host.base64Encode(concatBytes(prefix, data));
}

function putUint32BE(data, offset, value) {
  for (let index = 0; index < 4; index++) {
    data[offset + index] = (value >>> (24 - 8 * index)) & 255;
  }
}

function signPlayer(rawQuery, body, aid, deviceId, nowMs, nonce) {
  const stamp = Math.floor(nowMs / secondMs) >>> 0;
  const headers = {};
  const queryHash = host.md5(rawQuery);
  const payload = new Array(20).fill(0);
  for (let index = 0; index < 4; index++) {
    payload[index] = queryHash[index];
  }
  if (body !== null) {
    const bodyHash = host.md5(body);
    for (let index = 0; index < 4; index++) {
      payload[4 + index] = bodyHash[index];
    }
    headers["X-SS-STUB"] = host.hexEncode(bodyHash).toUpperCase();
  }
  [0, 6, 11, 28].forEach((value, index) => {
    payload[12 + index] = value;
  });
  putUint32BE(payload, 16, stamp);
  const key = [0x44, 0xb9, 0xb9, 0xd9, 0xa4, 0xae, 0xf9, 0xfc, 0xa4, 0x93, 0xaa, 0x75, 0x7c, 0xa3, 0xc2, 0xc4, 0xa4, 0x96, 0x93, 0x8f];
  for (let index = 0; index < 20; index++) {
    payload[index] ^= key[index];
  }
  for (let index = 0; index < 20; index++) {
    const mixed = rotl8(payload[index], 4) ^ payload[(index + 1) % 20];
    payload[index] = reverse8(mixed) ^ 0xff ^ 20;
  }
  headers["X-Khronos"] = String(stamp);
  headers["X-Gorgon"] = host.hexEncode([0x84, 0x04, 0x40, 0x1c, 0, 0].concat(payload));
  headers["X-SS-Req-Ticket"] = String(nowMs);
  headers["X-Argus"] = playerArgus(rawQuery, body, stamp, deviceId, nonce);
  headers["X-Ladon"] = ladon(aid, stamp, sliceBytes(nonce, 2, 6), aid);
  return headers;
}

function signComment(rawQuery, aid, nowMs, nonce) {
  const stamp = Math.floor(nowMs / secondMs) >>> 0;
  const head2 = ((nonce[0] % 7) + 1) << 5;
  const head3 = 0xe0 | (nonce[1] & 15);
  const seed = new Array(20).fill(0);
  const hash = host.md5(rawQuery);
  for (let index = 0; index < 4; index++) {
    seed[index] = hash[index];
  }
  [0, 1, 7, 4].forEach((value, index) => {
    seed[12 + index] = value;
  });
  putUint32BE(seed, 16, stamp);
  const key = [0x4a, 0, 0x16, head3, 0x47, 0x6c, 0, head2];
  const box = [];
  for (let index = 0; index < 256; index++) {
    box.push(index);
  }
  let j = 0;
  for (let index = 0; index < 256; index++) {
    j = (j + box[index] + key[index & 7]) & 255;
    box[index] = box[j];
  }
  j = 0;
  for (let offset = 0; offset < 20; offset++) {
    const index = (offset + 1) & 255;
    j = (j + box[index]) & 255;
    box[index] = box[j];
    seed[offset] ^= box[(box[index] + box[j]) & 255];
  }
  for (let index = 0; index < 20; index++) {
    seed[index] = reverse8(rotl8(seed[index], 4) ^ seed[(index + 1) % 20]) ^ 0xeb;
  }
  return {
    "X-Gorgon": host.hexEncode([0x84, 4, head2, head3, 0, 0].concat(seed)),
    "X-Khronos": String(stamp),
    "X-SS-Req-Ticket": String(nowMs),
    "X-SS-STUB": "",
    "X-Argus": commentArgus(rawQuery, stamp, nonce),
    "X-Ladon": ladon(aid, stamp, sliceBytes(nonce, 2, 6), "3019"),
  };
}

// Derived from N3urda/hongguoTV Signer/AesV3/V5Constants and drpys 22261ad; SPDX-License-Identifier: GPL-3.0-only.
const playbackV5Magic = host.hexDecode("2d4b4fca49750d433fb5ae2c226dcc56");
const playbackV5SignKey = host.hexDecode("b23c2a470a20d105dc3f8c4438f8272ed46d6c89ffdcdedd5108698d26e9489d");
const playbackV5Sbox = host.hexDecode(
  "53290fe9e51f316f90f74a7e034d367784ab49237cd0135cdc632c322fd3be0e2624a417ecd9151a7ff64f60730a87f9445ec6ada2f865d22b696c4188f24c0d" +
  "f37b75510b939f6bc2fe6883e68bc8c722181ba0bdb08c9871b50c9a16b46eea8eed20ba4b8a14e0fcf1468dbbef05a93e5a9d7dcf06898635c1fd99f5de287a" +
  "80c594daaab19b6279fbd75070cb52eb2555c456e39e7839853874e2f0013ac0b64742d8ca10e4b79c955de8b843ce4ed464a6a72ed508091c92e7b3eedd1e1d" +
  "d12afac321618fa3d65f9167c982f43d66a53c6a1997585b346dbf9672ff37cdbc073b2dae11453304df00815476b2a13fccdb30b957a8acafe1274002485912" +
  "38922563e36406d37a24100b7902a028044e218453c2a399199c9d13dc40c55ba67e502273850ebdc1a2e2188b8f2d9e3cb909b8c46a2a9f4a6dd93007eafa65" +
  "b7b3a881aa908cc74f0ad76bbbb58617c37012ca05a469fd44e62eecf1e4272ce860c0ae5eadf99b20d8f0234174006f3f110d7657d01645d4eff8f71471cbfe" +
  "1cb2f52648727bf3c9de55153e031b4d61757db63dbf7782eeafe9018a8891362fb14759ac32bab03b349aeb5a377c5156be4c8dfbe13a684bda39cf836697c8" +
  "94545fe0f2491acea9fc6252f4ff1e0fe72bd2df6e67a7f635e5bcc6d1a5dd951d89960887a18eb40c785cdb1f80ed42299333ab98cdd67f316cd54346585dcc" +
  "d759fb722789b08807cc0fda293f7e5e1819bb0353517020b31d3d00374952bea2c421e862040a9ec892a05b266b7a0d0cc316f483b81af39715657ffe32ad8d" +
  "e0c13077646035236ee5363e5f900e9a7cf850a81cd9960b6df73317226f99eaa6fff15cec34acb98246639b918ab2851466a7cdfc4ad1b52c2ae95a58d3734e" +
  "47ddd5b7560193f644ef9c408b7dee39b4d6aabf4de761e3252d4c7ba3843187745d55e6a5db05d42b45caed43c0c5d0b64bfa9d94a4a9d8f2f0e1a108dcfd28" +
  "8fd2bc1fc7bd675412138169cb09249875ba3b68cfb11180afae104fc9789571c6dfce02413886796ae21e3c488cc21b9f423a066c2eabf98e2fdeeb5776e4f5" +
  "d09a515ba58cbbab3e37b09fd4f6d9244df80512e84cd7956be301cf64f1429d58577cc241f3a2c655144f81aaf95a4e108da894b38970561ae9002619fbbac9" +
  "1fa922ed202bfc62cb08e0de2a7f3631435f8b47c8a3c563b4db4071ce74c46da6fa696a9e282d1e825d663b93bfd56c48dce1884bb10fccea063929f746443f" +
  "d830a4232e53da21a1f2d1bdfebc3a02c10a1b8ad31d04fd616590d272ac737e98eb33af60528716bee78ec0ee8699031177277d9cff32542c67caf5f4459168" +
  "1335ae0e178f3409a7803db83892dde5b9b7f0c750e24aef077badd678a09b850b84ec1597e4963cb5e675df1c0d6fb618496ecd76c35c798325590c2fb27a5e"
);
const playbackV5HashTable = [
  0xebb64faf, 0x07aadcc2, 0xcf3187bf, 0xe01138ff, 0x6d0bfcff, 0x5a30a3be, 0xb41ad638, 0x34180eb8,
  0xf233eb6f, 0xb1a584cc, 0xccc30dc7, 0x47d1db51, 0xd55653de, 0x70a84fa1, 0x57473c12, 0xf76f0288,
  0x2c077f0a, 0xda0dcad0, 0xfbb86f6c, 0xfdc4cf00, 0x688a020d, 0xe676c6a6, 0x8cd6338b, 0x1a3c8d0e,
  0xcce8b06b, 0x6ad0ed0b, 0xa0522717, 0xdc71ac83, 0x2285db71, 0xd5b4dda6, 0x736f8650, 0x6560306c,
  0x617ce2a6, 0xe423417e, 0x0a40e143, 0x544e4032, 0x88dffb2a, 0x716c1ae0, 0x4c467a88, 0x05b23bb3,
  0xe1d0b866, 0xbaa3dcb8, 0xae3374d3, 0xc3381a50, 0x1702f75b, 0xfe6da368, 0xf0b4cf48, 0x4e0ffbb8,
  0x72aad10d, 0x26c53a3d, 0xf2bce0f6, 0xb4557581, 0x4a257fdd, 0x8c3182a2, 0xab0b3b86, 0x3d5dfb14,
  0x4f103634, 0xd37b52d7, 0x444eff16, 0xeb0a33d1, 0x6ca86f6e, 0x00284ba7, 0x08387cfa, 0x5fb37586
];
let playbackV5Process = null;

function playbackV5Le32(value) {
  return new Uint8Array([value & 255, (value >>> 8) & 255, (value >>> 16) & 255, (value >>> 24) & 255]);
}

function playbackV5IV(queryHashBytes, bodyMd5Bytes, ts) {
  let value = 0x20230928;
  for (const data of [queryHashBytes, bodyMd5Bytes, playbackV5Le32(ts)]) {
    for (let index = 0; index < data.length; index++) {
      value = (index & 1) === 0
        ? (value >>> 4) ^ value ^ (value << 6) ^ data[index]
        : ~((value >>> 7) ^ value ^ (data[index] | (value << 12)));
    }
  }
  return value;
}

function playbackV5Hash(queryHashBytes, bodyMd5Bytes, ts) {
  if (queryHashBytes.length !== 32 || bodyMd5Bytes.length !== 16) {
    throw new Error("V5 hash requires a 32-byte query hash and a 16-byte body hash");
  }
  if ((playbackV5IV(queryHashBytes, bodyMd5Bytes, ts) & 15) !== 12) {
    throw new Error("Unsupported V5 hash branch");
  }
  const iv = 0x9d4a97c2;
  const count = (iv + ts) | 0;
  const table = playbackV5HashTable.map((value) => rotl32(value, -((count + 1) & 255)));
  const shift = (count + 2) & 7;
  const padding = [0xfa, 0x45, 0x61, 0xd7].map((value) => ((value | (value << 8)) >>> shift) & 255);
  const data = concatBytes(queryHashBytes, bodyMd5Bytes, playbackV5Le32(ts), padding, [0, 0, 0, 0, 0, 0, 1, 0xa0]);
  const words = [];
  for (let index = 0; index < data.length; index += 4) {
    words.push((data[index] << 24) | (data[index + 1] << 16) | (data[index + 2] << 8) | data[index + 3]);
  }
  for (let index = 0; index < 112; index++) {
    const x = words[index + 1];
    const y = words[index + 14];
    words.push((words[index] + words[index + 9] +
      (rotl32(x, 14) ^ rotl32(x, 25) ^ (x >>> 3)) +
      (rotl32(y, 13) ^ rotl32(y, 15) ^ (y >>> 10))) | 0);
  }
  const initial = [0x7aba4fc8, 0x67166507, 0x6403fa00, 0x340f512f, 984304912, 3005047866, 2874125293, 2152413264]
    .map((value) => rotl32(value, -count));
  const state = initial.slice();
  for (let index = 0; index < 96; index++) {
    const base = (iv + index) | 0;
    const choose = ((state[4] ^ state[0]) & state[1]) ^ state[4];
    const sigma1 = rotl32(state[1], 26) ^ rotl32(state[1], 21) ^ rotl32(state[1], 7);
    const mixed = (words[base & 127] + choose + sigma1 + table[base & 63] + state[6]) | 0;
    const sigma0 = rotl32(state[3], 30) ^ rotl32(state[3], 19) ^ rotl32(state[3], 10);
    const majority = (state[3] & state[5]) | ((state[3] | state[5]) & state[2]);
    const old = state[7];
    state.unshift(state.pop());
    state[7] = (sigma0 + majority + mixed) | 0;
    state[0] = (old + mixed) | 0;
  }
  const digest = new Uint8Array(32);
  for (let index = 0; index < 8; index++) {
    putUint32BE(digest, index * 4, (state[index] + initial[index]) | 0);
  }
  const folded = new Uint8Array(16);
  for (let index = 0; index < 16; index++) {
    folded[index] = digest[index] ^ digest[index + 16];
  }
  let check = 0x20220420;
  for (let index = 0; index < 12; index++) {
    const even = (index & 1) === 0;
    const temp = (check >>> (even ? 3 : 5)) ^ check;
    check = (even ? folded[index] ^ (check << 7) : ~(folded[index] | (check << 11))) ^ temp;
  }
  return concatBytes(folded, playbackV5Le32(((check | 4) ^ 0x1000000) | 0x20));
}

function playbackV5Carrier(keyBytes, ivBytes, sourceBytes, ts) {
  if (keyBytes.length !== 16 || ivBytes.length !== 16 || sourceBytes.length < 248) {
    throw new Error("V5 carrier requires 16-byte key/IV and at least 248 source bytes");
  }
  const variant = ts & 3;
  const box = sliceBytes(playbackV5Sbox, variant * 256, (variant + 1) * 256);
  const con = [[2, 0, 3, 1], [1, 3, 2, 0], [3, 2, 1, 0], [2, 3, 1, 0]][variant];
  const order = [
    [0, 9, 14, 15, 4, 13, 2, 7, 8, 1, 6, 3, 12, 5, 10, 11],
    [0, 9, 14, 11, 4, 13, 2, 3, 8, 1, 6, 15, 12, 5, 10, 7],
    [0, 9, 14, 3, 4, 13, 2, 15, 8, 1, 6, 11, 12, 5, 10, 7],
    [0, 9, 14, 15, 4, 13, 2, 3, 8, 1, 6, 11, 12, 5, 10, 7]
  ][variant];
  const initial = [0xbbb5de72, 0xd4638d5b, 0x92a5f73b, 0x89f8a1c9][variant];
  const initialBytes = playbackV5Le32(initial);
  const expanded = new Uint8Array(48);
  for (let index = 0; index < 16; index++) {
    expanded[index] = initialBytes[index & 3] ^ keyBytes[index];
  }
  let rounds = 8;
  for (let index = 4; index < 12; index++) {
    const at = 4 * (index - 1);
    let a = expanded[at];
    let b = expanded[at + 1];
    let c = expanded[at + 2];
    let d = expanded[at + 3];
    if ((index & 3) === 0) {
      const next = ((initial >> (rounds & 24)) ^ box[b]) & 255;
      b = box[c];
      c = box[d];
      d = box[a];
      a = next;
    }
    rounds += 2;
    expanded[at + 4] = a ^ expanded[at - 12];
    expanded[at + 5] = b ^ expanded[at - 11];
    expanded[at + 6] = c ^ expanded[at - 10];
    expanded[at + 7] = d ^ expanded[at - 9];
  }
  function xt(value) {
    return ((value << 1) ^ ((value & 128) !== 0 ? 0x1b : 0)) & 255;
  }
  function block(value) {
    let rows = [0, 1, 2, 3].map((index) => sliceBytes(value, index * 4, index * 4 + 4));
    function addCon(offset) {
      for (let i = 0; i < 4; i++) {
        for (let j = 0; j < 4; j++) {
          rows[i][j] ^= expanded[(offset + i) * 4 + con[j]];
        }
      }
    }
    addCon(0);
    for (let round = 1; round <= 2; round++) {
      for (let i = 0; i < 4; i++) {
        for (let j = 0; j < 4; j++) {
          rows[i][j] = box[rows[i][j]];
        }
      }
      const before = rows.map((row) => row.slice());
      rows = con.map((index) => before[index]);
      const flat = concatBytes(...rows);
      for (let index = 0; index < 16; index++) {
        rows[Math.floor(index / 4)][index % 4] = flat[order[index]];
      }
      if (round === 1) {
        rows = rows.map((row) => con.map((index) => row[index]));
        for (let index = 0; index < 4; index++) {
          const mixed = rows[0][index] ^ rows[1][index] ^ rows[2][index] ^ rows[3][index];
          const first = rows[0][index];
          rows[0][index] ^= mixed ^ xt(rows[0][index] ^ rows[1][index]);
          rows[1][index] ^= mixed ^ xt(rows[1][index] ^ rows[2][index]);
          rows[2][index] ^= mixed ^ xt(rows[2][index] ^ rows[3][index]);
          rows[3][index] ^= mixed ^ xt(rows[3][index] ^ first);
        }
      }
      addCon(round * 4);
    }
    for (let i = 0; i < 4; i++) {
      for (let j = 0; j < 4; j++) {
        rows[i][j] ^= expanded[(4 + i) * 4 + j];
      }
    }
    return concatBytes(...rows);
  }
  const wire = [6, 5, 3, 4, 2, 7, 1, 0];
  const compact = [1, 7, 3, 6, 2, 0, 4, 5];
  const plaintext = new Uint8Array(32);
  for (let i = 0; i < 31; i++) {
    for (let j = 0; j < 8; j++) {
      plaintext[i] |= ((sourceBytes[i * 8 + j] >>> wire[j]) & 1) << compact[j];
    }
  }
  plaintext[31] = 1;
  const input = new Uint8Array(16);
  for (let index = 0; index < 16; index++) {
    input[index] = plaintext[index] ^ ivBytes[index];
  }
  const first = block(input);
  for (let index = 0; index < 16; index++) {
    input[index] = plaintext[index + 16] ^ first[index];
  }
  const key = concatBytes(first, block(input));
  const out = concatBytes([key[31]], sourceBytes);
  for (let i = 0; i < 31; i++) {
    for (let j = 0; j < 8; j++) {
      const at = 1 + i * 8 + j;
      out[at] = (out[at] & ~(1 << wire[j])) | (((key[i] >>> compact[j]) & 1) << wire[j]);
    }
  }
  return out;
}

function playbackV5Proto(fields) {
  const out = [];
  for (const [tag, value] of fields) {
    if (typeof value === "number") {
      varintField(out, tag, value < 0 ? -value * 2 - 1 : value * 2);
    } else {
      const bytes = typeof value === "string" ? host.utf8Encode(value) : value;
      if (bytes.length !== 0) {
        bytesField(out, tag, bytes);
      }
    }
  }
  return new Uint8Array(out);
}

function playbackV5Xmxor(data, key) {
  const encoded = new Uint8Array(data.length);
  for (let index = 0; index < data.length; index++) {
    const at = (index * 4) & 28;
    const d0 = key[at];
    const d1 = key[at + 1];
    let mixed = rotl8(data[index], 4) + d0;
    mixed = ~mixed ^ d1;
    mixed = rotl8(mixed & 255, 3);
    mixed = (mixed + d1) & 255;
    mixed ^= d0;
    encoded[data.length - index - 1] = ~mixed & 255;
  }
  const lastIndex = encoded.length - 1;
  const last = encoded[lastIndex] ^ encoded[lastIndex - 1];
  const first = encoded[0];
  encoded[0] = (~last + first) & 255;
  encoded[1] = ((encoded[0] ^ encoded[lastIndex] ^ 254) + encoded[1]) & 255;
  encoded[2] = (encoded[2] + ((last - first) ^ rotl8(encoded[1], 3) ^ 2)) & 255;
  for (let index = 0; index < encoded.length - 4; index++) {
    const mixed = rotl8(encoded[index + 2], 3) ^ encoded[index + 1] ^ (index + 3);
    encoded[index + 3] = (~mixed + encoded[index + 3]) & 255;
  }
  encoded[lastIndex] ^= encoded[lastIndex - 1];
  let sum = 0;
  for (let index = 1; index < encoded.length; index++) {
    sum += encoded[index];
  }
  encoded[0] = ((encoded[0] ^ encoded[1]) + sum) & 255;
  return encoded;
}

function playbackV5Helios(ts) {
  const prefix = host.randomBytes(4);
  const ascii = host.utf8Encode(host.hexEncode(host.md5(concatBytes(prefix, host.utf8Encode("8662")))));
  let left = readU64(ascii, 0);
  let right = readU64(ascii, 8);
  const queue = [readU64(ascii, 16), readU64(ascii, 24)];
  const keys = [];
  for (let index = 0; index < 34; index++) {
    keys.push(left);
    const mixed = ((rotl64(right, -8) + left) & mask64) ^ BigInt(index);
    queue.push(mixed);
    left = mixed ^ rotl64(left, 3);
    right = queue.shift();
  }
  const data = pad16(host.utf8Encode(ts + "-646637794-8662"));
  for (let offset = 0; offset < data.length; offset += 16) {
    let a = readU64(data, offset);
    let b = readU64(data, offset + 8);
    for (const key of keys) {
      b = key ^ ((a + rotl64(b, -8)) & mask64);
      a = b ^ rotl64(a, 3);
    }
    writeU64(data, offset, a);
    writeU64(data, offset + 8, b);
  }
  return host.base64Encode(concatBytes(prefix, data));
}

function playbackV5Medusa(queryHash, f13, ts, who, nowMs) {
  if (playbackV5Process === null) {
    playbackV5Process = {
      nonce: host.base64Encode(host.randomBytes(18)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, ""),
      started: nowMs
    };
  }
  const flags = new Uint8Array(8);
  const deviceInfo = playbackV5Proto([
    [1, 1], [2, 2], [3, "8662"], [4, who.device_id], [5, playbackV5Process.nonce],
    [6, "!noperm!"], [12, "Asia/Shanghai,8"], [13, "zh_CN"], [22, who.os_version],
    [25, playbackV5Process.started], [30, who.device_type], [31, who.device_brand],
    [32, who.device_type], [34, who.device_brand]
  ]);
  const env = playbackV5Proto([
    [6, "v04.10.03.04-bugfix"], [8, who.channel], [12, deviceInfo], [14, who.version_name]
  ]);
  const message = playbackV5Proto([
    [1, playbackV5Magic], [2, 5], [3, u32le(host.randomBytes(4), 0)], [4, "8662"],
    [5, who.device_id], [6, "646637794"], [7, who.version_name], [8, "v04.10.03-ml-android"],
    [9, 0x040a0300], [10, flags], [12, ts], [13, f13], [14, sliceBytes(queryHash, 0, 6)],
    [15, playbackV5Proto([[1, 1], [2, 1], [3, 1], [5, 1]])], [17, ts], [20, "none"],
    [21, 377], [23, env],
    [24, '{"cmr":16777216,"cmr2":16777216,"un_h":11,"vpn":0,"kd":0,"dyn":"","do":1,"tk":true}']
  ]);
  const nonce = u32le(host.randomBytes(4), 0);
  const hash = sm3(concatBytes(playbackV5SignKey, playbackV5Le32(nonce), playbackV5SignKey));
  const high = (nonce >>> 16) & 255;
  const seed = playbackV5Le32(~(((high << 11) | (nonce >>> 24)) ^ (high >>> 5) ^ high));
  const transformed = concatBytes(flags, playbackV5Xmxor(message, hash)).reverse();
  for (let index = 0; index < transformed.length; index++) {
    transformed[index] ^= seed[(~index) & 3];
  }
  const check = 0x18000001 | ((queryHash[0] & 63) << 14) | ((f13[0] & 63) << 8);
  const packed = concatBytes([0xca], host.randomBytes(4), playbackV5Le32(check), transformed, [(nonce >>> 16) & 255, (nonce >>> 24) & 255]);
  const encrypted = playbackV5Carrier(
    host.md5(sliceBytes(playbackV5SignKey, 0, 16)),
    host.md5(sliceBytes(playbackV5SignKey, 16, 32)),
    packed,
    ts
  );
  const prefix = concatBytes(playbackV5Le32(5), playbackV5Magic);
  const stamp = playbackV5Le32(ts);
  for (let index = 0; index < prefix.length; index++) {
    prefix[index] ^= stamp[index & 3];
  }
  return host.base64Encode(concatBytes(prefix, [nonce & 255, (nonce >>> 8) & 255, 0, 1], encrypted));
}

function signPlaybackV5(base, values, bodyBytes, nowMs) {
  const ts = Math.floor(nowMs / 1000) | 0;
  const hasBody = bodyBytes !== null && bodyBytes !== undefined;
  const bodyMd5 = hasBody ? host.md5(bodyBytes) : new Uint8Array(16);
  const params = Object.assign({}, values);
  for (let offset = 0; offset < 1024; offset++) {
    params._rticket = String(nowMs + offset);
    const query = encodeQuery(params);
    const queryHash = sm3(host.utf8Encode(query));
    if ((playbackV5IV(queryHash, bodyMd5, ts) & 15) !== 12) {
      continue;
    }
    const who = {};
    for (const name of ["device_id", "version_name", "os_version", "device_type", "channel"]) {
      who[name] = queryValue(query, name);
      if (who[name] === "") {
        throw new Error("播放签名缺少设备字段：" + name);
      }
    }
    who.device_brand = queryValue(query, "device_brand") || "HONOR";
    const f13 = playbackV5Hash(queryHash, bodyMd5, ts);
    const headers = {
      "X-Khronos": String(ts),
      "X-Helios": playbackV5Helios(ts),
      "X-Medusa": playbackV5Medusa(queryHash, f13, ts, who, nowMs)
    };
    if (hasBody) {
      headers["X-SS-STUB"] = host.hexEncode(bodyMd5).toUpperCase();
      headers["Content-Type"] = "application/json; charset=utf-8";
    }
    return { url: base + "?" + query, headers };
  }
  throw new Error("无法在 1024 次 ticket 尝试内生成 V5 播放签名");
}

function contentKey(value) {
  if (value.length > 1024) {
    throw new Error("红果媒体密钥数据过长");
  }
  let raw;
  try {
    raw = host.base64Decode(value);
  } catch (error) {
    raw = null;
  }
  if (raw === null || raw.length < 3) {
    throw new Error("红果媒体密钥编码无效");
  }
  const tagLength = (raw[0] ^ raw[1] ^ raw[2]) - 48;
  const contentLength = raw.length - tagLength - 1;
  if (tagLength < 1 || contentLength < 33 || contentLength >= raw.length) {
    throw new Error("红果媒体密钥结构无效");
  }
  const seed = raw[raw.length - tagLength - 2] ^ raw[raw.length - tagLength - 1];
  let tag = "";
  for (let index = 0; index < tagLength; index++) {
    tag += String.fromCharCode(raw[raw.length - tagLength + index] ^ seed);
  }
  if (tag === "app_v2" || tag === "web_v2") {
    throw new Error("红果媒体密钥版本暂不支持");
  }
  const decoded = [];
  let previousEven = 250;
  let previousOdd = 85;
  for (let index = 0; index < contentLength; index++) {
    const current = raw[1 + index];
    let previous = previousEven;
    if (index % 2 === 0) {
      previousEven = current;
    } else {
      previous = previousOdd;
      previousOdd = current;
    }
    decoded.push(((previous ^ current) - 21 - popCount(index)) & 255);
  }
  const paddingCharacter = String.fromCharCode(decoded[0]);
  const padding = /^[0-9a-zA-Z]$/.test(paddingCharacter) ? parseInt(paddingCharacter, 36) : NaN;
  if (Number.isNaN(padding) || contentLength - padding - 1 !== 32) {
    throw new Error("红果媒体密钥内容无效");
  }
  const hex = String.fromCharCode.apply(null, decoded.slice(1, 33));
  let key;
  try {
    key = /^[0-9a-fA-F]{32}$/.test(hex) ? host.hexDecode(hex) : null;
  } catch (error) {
    key = null;
  }
  if (key === null || key.length !== 16) {
    throw new Error("红果媒体密钥不是有效的 AES-128 密钥");
  }
  return host.base64Encode(key);
}

function decodeBase64Text(value) {
  try {
    return host.utf8Decode(host.base64Decode(value)).trim();
  } catch (error) {
    return null;
  }
}

function mediaAddresses(info) {
  const addresses = [];
  const add = (value) => {
    if (typeof value === "string") {
      let address = value.trim();
      if (address.length > 8192) {
        return;
      }
      if (!httpAddress(address)) {
        address = decodeBase64Text(address);
        if (address === null) {
          return;
        }
      }
      if (httpAddress(address) && !addresses.includes(address)) {
        addresses.push(address);
      }
    } else if (Array.isArray(value)) {
      value.forEach(add);
    }
  };
  if (isRecord(info)) {
    for (const key of ["main_url", "backup_url", "backup_url_1", "backup_url_2", "backup_urls", "url_list"]) {
      add(info[key]);
    }
  }
  return addresses;
}

function randomHex(size) {
  return host.hexEncode(host.randomBytes(size));
}

function uuidLike() {
  const raw = randomHex(16);
  return raw.slice(0, 8) + "-" + raw.slice(8, 12) + "-" + raw.slice(12, 16) + "-" + raw.slice(16, 20) + "-" + raw.slice(20);
}

function newDeviceId() {
  let value = 0n;
  for (const byte of host.randomBytes(8)) {
    value = (value << 8n) | BigInt(byte);
  }
  return (1000000000000000000n + (value % 8000000000000000000n)).toString();
}

function emptyCursor() {
  return { offset: 0, sessionId: "", lastId: "", pageSignature: "", initialized: false, exhausted: false, updatedAt: "0001-01-01T00:00:00Z" };
}

function freshState() {
  return {
    version: 1,
    deviceId: newDeviceId(),
    installId: newDeviceId(),
    helperDeviceId: newDeviceId(),
    helperInstallId: newDeviceId(),
    feeds: {},
  };
}

function readState() {
  return cacheRead("state");
}

function writeState(state) {
  cacheWrite("state", state, 0);
  return state;
}

function currentState() {
  return readState() || host.exclusive(() => readState() || writeState(freshState()));
}

function updateState(change) {
  return host.exclusive(() => {
    const state = readState() || freshState();
    change(state);
    return writeState(state);
  });
}

function deviceOf(state, helper) {
  if (helper) {
    return [state.helperDeviceId || "", state.helperInstallId || "", state.helperRegistered === true];
  }
  return [state.deviceId || "", state.installId || "", state.registered === true];
}

function appQuery(deviceId, installId) {
  return {
    aid: "8662", app_name: "novelread", version_code: "73532", version_name: "7.3.5.32",
    manifest_version_code: "73532", update_version_code: "73532", channel: "update_64",
    device_platform: "android", os: "android", ssmix: "a", device_type: "25053RT47C",
    device_brand: "Redmi", language: "zh", os_api: "36", os_version: "16",
    resolution: "1280*2772", dpi: "520", ac: "wifi", device_id: deviceId, iid: installId,
  };
}

function registerDevice() {
  const header = {
    display_name: "红果免费短剧", aid: 8662, app_version: "7.3.5.32", version_code: 73532,
    manifest_version_code: 73532, update_version_code: 73532, channel: "update_64", package: "com.phoenix.read",
    app_language: "zh", os: "Android", os_version: "16", os_api: 36, device_model: "25053RT47C",
    device_brand: "Redmi", device_manufacturer: "Xiaomi", cpu_abi: "arm64-v8a", density_dpi: 520,
    display_density: "xxhdpi", resolution: "2772x1280", language: "zh", timezone: 8, access: "wifi",
    openudid: randomHex(8), clientudid: uuidLike(), cdid: uuidLike(),
    region: "CN", tz_name: "Asia/Shanghai", tz_offset: 28800, sim_region: "cn", device_platform: "android",
    not_request_sender: 0, is_system_app: 0, sdk_flavor: "china", rom: "OS2.0", rom_version: "BP2A.250605.031.A3",
  };
  const body = JSON.stringify({ magic_tag: "ss_app_log", header, _gen_time: Date.now() });
  const query = appQuery("", "");
  delete query.device_id;
  delete query.iid;
  query.req_id = uuidLike();
  const ticket = host.reserve({ url: deviceRegisterUrl });
  query._rticket = String(Date.now());
  const response = host.fetch({
    method: "POST", url: deviceRegisterUrl + "?" + encodeQuery(query), body, ticket,
    limit: 64 * 1024, timeoutMs: appRequestTimeoutMs, followRedirects: true, anyStatus: true,
    headers: { "User-Agent": appUserAgent, Accept: "application/json", "Content-Type": "application/json; charset=utf-8" },
  });
  if (response.status >= 500) {
    throw new Error("红果设备注册 HTTP " + response.status);
  }
  let result;
  try {
    result = parseJson(response.body);
  } catch (error) {
    result = undefined;
  }
  if (result === undefined) {
    throw new Error("红果设备注册收到的不是接口数据（HTTP " + response.status + "）");
  }
  if (response.status !== 200) {
    throw failure("红果设备注册 HTTP " + response.status, { rejection: true });
  }
  const deviceId = mapString(result, "device_id_str", "device_id");
  const installId = mapString(result, "install_id_str", "install_id");
  if (!numericId(deviceId) || !numericId(installId) || deviceId === "0" || installId === "0") {
    throw failure("红果设备注册未返回设备号", { rejection: true });
  }
  return { deviceId, installId };
}

function ensureDevice(helper, rejected) {
  const settled = (state) => {
    const [current, , registered] = deviceOf(state, helper);
    return rejected === "" ? registered : rejected !== current;
  };
  if (settled(currentState())) {
    return;
  }
  host.exclusive(() => {
    const state = readState() || freshState();
    if (settled(state)) {
      return;
    }
    const paused = host.cacheGet("registerPause");
    if (paused !== null) {
      throw new Error("红果设备注册暂不可用：" + paused);
    }
    let registered;
    try {
      registered = registerDevice();
    } catch (error) {
      if (error.rejection) {
        host.cacheSet("registerPause", message(error), registerPauseMs);
      }
      throw error;
    }
    if (helper) {
      state.helperDeviceId = registered.deviceId;
      state.helperInstallId = registered.installId;
      state.helperRegistered = true;
    } else {
      state.deviceId = registered.deviceId;
      state.installId = registered.installId;
      state.registered = true;
    }
    writeState(state);
  });
}

function remainingMs(deadline) {
  return deadline === undefined ? Infinity : deadline - Date.now();
}

function timeoutError() {
  return failure("红果请求超时", { timeout: true });
}

function playbackQuery(deviceId, installId) {
  return {
    aid: "8662", app_name: "novelread", version_code: "74332", version_name: "7.4.3.32",
    channel: "vivo_8662_64", device_platform: "android", device_type: "PGT-AN10", os_version: "12",
    update_version_code: "74332", iid: installId, cdid: uuidLike(), device_id: deviceId,
  };
}

function appRequest(method, path, extra, payload, options) {
  options = options || {};
  const comment = options.comment === true;
  const helper = options.helper === true;
  const deadline = options.deadline;
  const playback = path === paths.videoModel;
  const signed = !comment && path !== paths.bookmallTab;
  let lane = "";
  let registerError = null;
  if (signed) {
    try {
      ensureDevice(helper, "");
    } catch (error) {
      registerError = error;
    }
  }
  let [deviceId, installId] = deviceOf(currentState(), helper);
  if (helper) {
    if (deviceId === "" || !signed) {
      throw new Error("红果辅助设备不可用");
    }
    lane = "hongguo-helper";
  }
  const query = Object.assign(playback ? playbackQuery(deviceId, installId) : appQuery(deviceId, installId), extra || {});
  const body = payload === null || payload === undefined ? null : typeof payload === "string" ? payload : JSON.stringify(payload);
  const attempts = Math.min(Math.max(host.retries(), 1), 3);
  let lastError = null;
  let rotations = 0;
  for (let attempt = 0; attempt < attempts; attempt++) {
    if (attempt > 0) {
      if (remainingMs(deadline) <= attempt * secondMs) {
        throw lastError || timeoutError();
      }
      host.sleep(attempt * secondMs);
    }
    if (remainingMs(deadline) <= 0) {
      throw lastError || timeoutError();
    }
    const address = (playback ? playbackBaseUrl : appBaseUrl) + path;
    const nonce = comment ? host.randomBytes(11) : null;
    let ticket;
    try {
      ticket = host.reserve({ url: address, lane, background: options.background === true });
    } catch (error) {
      lastError = error;
      if (error.backoff) {
        throw error;
      }
      continue;
    }
    const now = Date.now();
    query._rticket = String(now);
    const rawQuery = encodeQuery(query);
    let requestUrl = address + "?" + rawQuery;
    const headers = playback
      ? { "User-Agent": playbackUserAgent, Accept: "application/json" }
      : { "User-Agent": appUserAgent, Accept: "application/json", "X-XS-From-Web": "0", "Sdk-Version": "2" };
    if (playback) {
      const prepared = signPlaybackV5(address, query, body === null ? null : host.utf8Encode(body), now);
      requestUrl = prepared.url;
      Object.assign(headers, prepared.headers);
    } else if (comment) {
      headers["Comment-Source"] = "601";
      headers["Server-Channel"] = "1000";
      Object.assign(headers, signComment(rawQuery, query.aid, now, nonce));
    } else if (signed) {
      Object.assign(headers, signPlayer(rawQuery, body, query.aid, query.device_id, now, host.randomBytes(11)));
    }
    if (body !== null) {
      headers["Content-Type"] = "application/json; charset=utf-8";
    }
    let response;
    try {
      response = host.fetch({
        method, url: requestUrl, headers, body: body === null ? "" : body, ticket,
        limit: responseLimit, timeoutMs: Math.min(appRequestTimeoutMs, remainingMs(deadline)),
        followRedirects: true, anyStatus: true, background: options.background === true,
      });
    } catch (error) {
      if (error.oversized) {
        throw new Error("红果 App 接口未返回有效数据");
      }
      lastError = error;
      if (error.backoff) {
        throw error;
      }
      continue;
    }
    if (response.status !== 200) {
      lastError = new Error("红果 App 接口 HTTP " + response.status);
      if (response.status >= 400 && response.status < 500) {
        throw lastError;
      }
      continue;
    }
    if (response.body.length === 0) {
      lastError = new Error("红果 App 接口未返回有效数据");
      if (signed && rotations < deviceRotations) {
        try {
          ensureDevice(helper, deviceId);
          registerError = null;
          rotations++;
          [deviceId, installId] = deviceOf(currentState(), helper);
          query.device_id = deviceId;
          query.iid = installId;
          attempt--;
        } catch (error) {
          registerError = error;
        }
      }
      if (registerError !== null) {
        lastError = new Error("红果 App 接口未返回有效数据（设备注册失败：" + message(registerError) + "）");
      }
      continue;
    }
    let result;
    try {
      result = parseJson(response.body);
    } catch (error) {
      result = null;
    }
    if (!isRecord(result)) {
      throw new Error("红果 App 接口返回格式异常");
    }
    const code = firstNonEmpty(mapString(result, "code", "Code", "status_code"), mapString(nested(result, "BaseResp"), "StatusCode"));
    if (code !== "" && code !== "0") {
      throw new Error("红果 App 接口暂不可用（" + truncate(code, 20) + "）");
    }
    return result;
  }
  throw lastError || new Error("红果 App 接口未返回有效数据");
}

function fetchSiteText(address, noCache) {
  return host.fetchText({ url: address, referer: siteBaseUrl + "/", noCache: noCache === true }).body;
}

function leadingJson(text, start) {
  const end = text.indexOf("</script>", start);
  if (end > start) {
    try {
      const value = parseJson(text.slice(start, end).replace(/[\s;]+$/, ""));
      return isRecord(value) ? value : null;
    } catch (error) {}
  }
  let depth = 0;
  let inString = false;
  let escaped = false;
  for (let index = start; index < text.length; index++) {
    const code = text.charCodeAt(index);
    if (inString) {
      if (escaped) {
        escaped = false;
      } else if (code === 92) {
        escaped = true;
      } else if (code === 34) {
        inString = false;
      }
      continue;
    }
    if (code === 34) {
      inString = true;
    } else if (code === 123 || code === 91) {
      depth++;
    } else if (code === 125 || code === 93) {
      depth--;
      if (depth === 0) {
        try {
          const value = parseJson(text.slice(start, index + 1));
          return isRecord(value) ? value : null;
        } catch (error) {
          return null;
        }
      }
    } else if (depth === 0 && code > 32) {
      return null;
    }
  }
  return null;
}

function parseRouterData(raw) {
  const match = /(?:window\.)?_ROUTER_DATA\s*=\s*/.exec(raw);
  return match ? leadingJson(raw, match.index + match[0].length) : null;
}

function routerLoaderMap(data, ...names) {
  const loader = nested(data, "loaderData");
  for (const name of names) {
    if (!isEmptyRecord(loader[name])) {
      return loader[name];
    }
  }
  for (const key of Object.keys(loader)) {
    for (const name of names) {
      const prefix = name.replace(/\$$/, "");
      if (prefix !== "" && key.startsWith(prefix) && !isEmptyRecord(loader[key])) {
        return loader[key];
      }
    }
  }
  return null;
}

function heat(row) {
  const hot = nested(row, "hot_score_data");
  const score = firstNonEmpty(mapString(hot, "score"), mapString(row, "hot_score"));
  if (score !== "") {
    const value = parseNumber(score);
    if (value >= 0 && Number.isFinite(value)) {
      return score;
    }
  }
  return mapString(hot, "text");
}

function onlineDate(row, now) {
  const date = timestampDate(mapString(row, "first_visible_time"));
  if (date !== "") {
    return date;
  }
  for (const value of anyList(row.sub_title_list)) {
    const label = mapString(nested(value), "content");
    if (label === "今日上新") {
      return chinaDate(now);
    }
    if (label === "昨日上新") {
      return chinaDate(now - 24 * 60 * minuteMs);
    }
    if (label.endsWith("上新")) {
      const found = normalizeDate(label);
      if (found !== "") {
        const [year, month, day] = found.split("-").map((part) => parseInt(part, 10));
        if (validDate(year, month, day)) {
          return found;
        }
      }
    }
  }
  return "";
}

function dramaFromRow(value, category) {
  if (!isRecord(value)) {
    return null;
  }
  const row = isEmptyRecord(value.video_data) ? value : value.video_data;
  const sourceId = firstNonEmpty(
    mapString(row, "series_id_str", "series_id"),
    mapString(value, "series_id_str", "series_id"),
    mapString(row, "keyword"),
    mapString(value, "keyword"),
  );
  if (!numericId(sourceId)) {
    return null;
  }
  const title = firstNonEmpty(mapString(row, "series_title", "series_name", "title"), mapString(value, "series_name", "name"), sourceId);
  const cover = firstNonEmpty(mapString(row, "series_cover", "cover"), mapString(value, "series_cover"));
  const intro = firstNonEmpty(mapString(row, "series_intro", "video_desc"), mapString(value, "series_intro"));
  const count = firstNonEmpty(mapString(row, "episode_cnt"), mapString(value, "episode_cnt"));
  let remark = firstNonEmpty(mapString(row, "episode_right_text"), mapString(value, "episode_right_text"));
  let releaseStatus = releaseStatusFromRemark(remark);
  const status = mapString(row, "series_status");
  if (status === "1") {
    releaseStatus = "finished";
  } else if (status === "0") {
    releaseStatus = "ongoing";
  }
  if (remark === "" && count !== "") {
    remark = "共" + count + "集";
  }
  const tags = mapStringList(row, "tags");
  for (const item of anyList(row.category_list)) {
    const name = mapString(item, "name");
    if (name !== "" && !tags.includes(name)) {
      tags.push(name);
    }
  }
  try {
    const schema = JSON.parse(mapString(row, "category_schema"));
    if (Array.isArray(schema)) {
      for (const item of schema) {
        if (isRecord(item) && typeof item.name === "string" && item.name !== "" && !tags.includes(item.name)) {
          tags.push(item.name);
        }
      }
    }
  } catch (error) {}
  let genre = mapString(row, "category_name", "categoryName", "category");
  if (genre === "" && tags.length > 0) {
    genre = tags[0];
  }
  return {
    id: host.dramaId(sourceId), source: host.source, sourceId, title, name: title, desc: intro, intro,
    cover, coverUrl: cover, categoryName: firstNonEmpty(genre, category), channelName: "红果", remark,
    totalEpisode: count, episodeCount: count, tags, releaseStatus, score: mapString(row, "score"),
    views: mapString(row, "series_play_cnt", "play_cnt"), heat: heat(row), onlineDate: onlineDate(row, Date.now()),
  };
}

function valueEmpty(value) {
  if (value === null || value === undefined) {
    return true;
  }
  const text = String(value).trim();
  return text === "" || text === "0";
}

function blank(value) {
  return typeof value !== "string" || value.trim() === "";
}

function mergeDramaMetadata(base, extra) {
  const merged = Object.assign({}, base);
  if ((merged.vip === null || merged.vip === undefined) && extra.vip !== null && extra.vip !== undefined) {
    merged.vip = extra.vip;
  }
  for (const key of ["id", "source", "sourceId", "title", "name", "desc", "intro", "channelName", "score", "views", "heat", "onlineDate"]) {
    if (blank(merged[key])) {
      merged[key] = extra[key];
    }
  }
  for (const key of ["cover", "coverUrl"]) {
    if (coverPathFromAny(merged[key]) === "") {
      merged[key] = extra[key];
    }
  }
  for (const key of ["totalEpisode", "episodeCount"]) {
    if (valueEmpty(merged[key])) {
      merged[key] = extra[key];
    }
  }
  if (blank(merged.categoryName) || (merged.categoryName === "首页" && !blank(extra.categoryName))) {
    merged.categoryName = extra.categoryName;
  }
  if (blank(merged.remark) || merged.remark === "在线观看") {
    merged.remark = extra.remark;
  }
  if (!Array.isArray(merged.tags) || merged.tags.length === 0) {
    merged.tags = extra.tags;
  }
  if (!merged.releaseStatus || merged.releaseStatus === "unknown") {
    merged.releaseStatus = extra.releaseStatus;
  }
  return merged;
}

function validCategory(category) {
  return genres.some((genre) => genre.key === category) || audioCategories.some((item) => item.key === category) || tagPattern.test(category);
}

function categories(force) {
  const base = genres.map((genre) => ({ id: genre.key, name: genre.name })).concat(audioCategories.map((item) => ({ id: item.key, name: item.name })));
  let tags;
  try {
    tags = fetchTagCategories();
  } catch (error) {
    return { items: base, incomplete: true };
  }
  return base.concat(tags);
}

function catalogHasMore(state) {
  return genres.some((genre) => !state || !(state.feeds[genre.key] && state.feeds[genre.key].exhausted));
}

function catalogPage(page, category) {
  if (audioCategories.some((item) => item.key === category)) {
    return audioCatalogPage(page, category);
  }
  if (category.startsWith(tagPrefix)) {
    return tagPage(category, page);
  }
  let items = [];
  let error = null;
  try {
    const result = appCatalog(category);
    items = result.items;
    if (result.failures !== "") {
      error = new Error(result.failures);
    }
  } catch (thrown) {
    error = thrown;
  }
  const state = currentState();
  let hasMore = catalogHasMore(state);
  if (category !== "") {
    const cursor = state.feeds["category:" + category];
    hasMore = !(cursor && cursor.exhausted);
  }
  if (items.length === 0 && error !== null && (category === "" || category === "short_play")) {
    const web = fetchWebCategory("real-drama?page=" + page, "真人剧");
    return { items: web.items, hasMore: page < web.pages };
  }
  if (error !== null && items.length === 0) {
    throw error;
  }
  return { items, hasMore, warning: error === null ? "" : message(error) };
}

function fetchWebCategory(route, category) {
  const body = fetchSiteText(siteBaseUrl + "/category/" + route);
  const page = routerLoaderMap(parseRouterData(body), "category_page", "category_$");
  if (page === null || page.isSuccess === false) {
    throw new Error("红果分类数据不可用，可能是页面结构或访问权限变化");
  }
  const items = anyList(page.recommendList).map((item) => dramaFromRow(item, category)).filter((drama) => drama !== null);
  const pages = parseInteger(mapString(nested(page, "pagination"), "totalPages"));
  return { items, pages: Number.isNaN(pages) ? 0 : pages };
}

function catalogPayload(scene, genre, offset, sessionId, sort, filterIds) {
  return {
    req_scene: scene, offset, limit: 54, req_type: "only_content", need_selector_panel: false,
    client_req_type: offset > 0 ? 2 : 3, session_id: sessionId, filter_ids: filterIds,
    select_items: {
      genre: [genre], sort, gender: [], category_dim_theme: [], category_dim_role: [], category_dim_epoch: [],
      online_time: [], creation_status: [],
    },
  };
}

function appCatalog(category) {
  let selected = genres;
  if (category !== "") {
    selected = genres.filter((genre) => genre.key === category);
    if (selected.length === 0) {
      throw new Error("红果分类无效");
    }
  }
  const feedKey = (key) => (category !== "" ? "category:" + key : key);
  const context = host.catalogContext();
  const state = currentState();
  let pageLimit = host.maxPages();
  if (pageLimit < 1) {
    pageLimit = defaultMaxPages;
  }
  pageLimit = Math.min(pageLimit, 200);
  const headLimit = Math.min(pageLimit, 3);
  if (!context.background) {
    pageLimit = Math.min(pageLimit, Math.max(1, Math.floor(3 / selected.length)));
  }
  const roundLimit = Math.max(pageLimit, headLimit);
  const scans = selected.map((genre) => {
    const cursor = Object.assign(emptyCursor(), state.feeds[feedKey(genre.key)] || {});
    if (!context.more && cursor.initialized) {
      return { cursor: emptyCursor(), tail: cursor, head: true, done: false, pages: 0 };
    }
    return { cursor, tail: emptyCursor(), head: false, done: cursor.exhausted, pages: 0 };
  });
  const seen = new Map();
  let dramas = [];
  const failures = [];
  for (let round = 0; round < roundLimit; round++) {
    let active = false;
    selected.forEach((genre, index) => {
      const scan = scans[index];
      if (scan.done || (!scan.head && scan.pages >= pageLimit)) {
        return;
      }
      active = true;
      const cursor = Object.assign({}, scan.cursor);
      const age = Date.now() - parseTime(cursor.updatedAt);
      if (!(age >= 0 && age <= 30 * minuteMs)) {
        cursor.sessionId = "";
      }
      const payload = catalogPayload(genre.scene, genre.key, cursor.offset, cursor.sessionId, ["online_time"], "");
      let items = [];
      let nextCursor = null;
      let pageError = null;
      let newItems = 0;
      for (let attempt = 0; attempt < 2; attempt++) {
        let result = null;
        let error = null;
        try {
          result = appRequest("POST", paths.landpage, null, payload);
        } catch (thrown) {
          error = thrown;
        }
        const retryable = error === null || cursor.sessionId !== "";
        items = [];
        if (error === null) {
          const parsed = parseCatalogPage(result, cursor, genre.name);
          items = parsed.items;
          nextCursor = parsed.cursor;
          error = parsed.error;
        }
        newItems = 0;
        for (const drama of items) {
          if (!host.isKnown(drama.id)) {
            newItems++;
          }
          if (seen.has(drama.id)) {
            const position = seen.get(drama.id);
            dramas[position] = mergeDramaMetadata(drama, dramas[position]);
          } else {
            seen.set(drama.id, dramas.length);
            dramas.push(drama);
          }
        }
        pageError = error;
        if (error === null) {
          break;
        }
        host.reportProgress(items);
        if (attempt > 0 || !retryable || error.backoff) {
          break;
        }
        payload.session_id = "";
      }
      if (pageError !== null) {
        failures.push(genre.name + ": " + message(pageError));
        scan.done = true;
        return;
      }
      scan.pages++;
      scan.cursor = nextCursor;
      scan.done = nextCursor.exhausted;
      let checkpoint = nextCursor;
      if (scan.head && newItems === 0 && !nextCursor.exhausted) {
        scan.done = true;
        if (scan.tail.exhausted || scan.tail.offset >= nextCursor.offset) {
          checkpoint = scan.tail;
        }
      }
      if (scan.head && (scan.done || scan.pages >= headLimit)) {
        scan.done = true;
      }
      updateState((saved) => {
        saved.feeds[feedKey(genre.key)] = checkpoint;
      });
      host.reportProgress(items);
    });
    if (!active) {
      break;
    }
  }
  dramas = stableSort(dramas, (left, right) => displayTitle(left) < displayTitle(right));
  return { items: dramas, failures: failures.join("\n") };
}

function parseCatalogPage(result, cursor, category) {
  const data = nested(result, "data");
  const rows = data.video_data;
  if (!Array.isArray(rows)) {
    return { items: [], cursor, error: new Error("App 分类数据格式异常") };
  }
  const items = [];
  const ids = [];
  for (const row of rows) {
    const drama = dramaFromRow(row, category);
    if (drama !== null) {
      items.push(drama);
      if (!ids.includes(drama.id)) {
        ids.push(drama.id);
      }
    }
  }
  const fail = (text) => ({ items, cursor, error: new Error(text) });
  if (rows.length > 0 && items.length === 0) {
    return fail("App 分类未返回可识别的剧集");
  }
  let next = parseInteger(mapString(data, "next_offset"));
  const hasMore = data.has_more;
  if (typeof hasMore !== "boolean" || (hasMore && Number.isNaN(next))) {
    return fail("App 分页标记无效，已保留上次位置");
  }
  if (Number.isNaN(next)) {
    next = cursor.offset + rows.length;
  }
  let lastId = "";
  let signature = "";
  if (items.length > 0) {
    lastId = items[items.length - 1].id;
    signature = host.hexEncode(host.sha256(ids.slice().sort().join("\n")));
  }
  if (hasMore && (items.length === 0 || next <= cursor.offset || next > 1000000 || signature === cursor.pageSignature)) {
    return fail("App 分页未前进，已保留上次位置");
  }
  if (!hasMore && (next < cursor.offset || next > 1000000)) {
    next = cursor.offset;
  }
  const session = mapString(data, "session_id");
  if (session.length > 4096 || /[\r\n\x00]/.test(session)) {
    return fail("App 分页会话无效，已保留上次位置");
  }
  const updated = Object.assign({}, cursor, {
    exhausted: !hasMore, initialized: true, offset: next, sessionId: session, lastId, pageSignature: signature,
    updatedAt: new Date().toISOString(),
  });
  return { items, cursor: updated, error: null };
}

function tagQuery(offset, session) {
  const query = {
    genre_type: "130", query_gender: "1", category_type: "5", page_version: "2", source: "detail",
    limit: String(tagPageSize), offset: String(offset), client_req_type: offset > 0 ? "2" : "3",
  };
  if (session !== "") {
    query.session_id = session;
  }
  return query;
}

function fetchTagCategories() {
  const query = Object.assign(tagQuery(0, ""), {
    category_id: tagPanelCategory, selected_item_from_front_page: tagPanelCategory,
    is_merged_landing_page: "true", category_new_page_715: "1",
  });
  const result = appRequest("GET", paths.tagLanding, query, null);
  const found = [];
  const seen = new Set();
  for (const row of anyList(nested(result, "data", "selector").rows)) {
    if (mapString(row, "type") !== "dialog_bottom") {
      continue;
    }
    for (const item of anyList(isRecord(row) ? row.items : null)) {
      const id = tagPrefix + mapString(item, "selector_item_id");
      const name = mapString(item, "show_name");
      if (name === "" || seen.has(id) || !tagPattern.test(id)) {
        continue;
      }
      seen.add(id);
      found.push({ id, name });
    }
  }
  if (found.length === 0) {
    throw new Error("红果题材列表为空");
  }
  return found;
}

function tagPage(category, page) {
  let cursor = cacheRead("tagCursor:" + category) || { page: 0, offset: 0, session: "" };
  if (cursor.page !== page - 1) {
    cursor = { page: page - 1, offset: (page - 1) * tagPageSize, session: "" };
  }
  const query = Object.assign(tagQuery(cursor.offset, cursor.session), {
    category_id: "0", selected_items: category.slice(tagPrefix.length), selected_order: "new_sort_hot",
  });
  const result = appRequest("GET", paths.tagLanding, query, null);
  const data = nested(result, "data");
  const rows = anyList(data.video_info);
  const dramas = rows.map((row) => dramaFromRow(row, "真人剧")).filter((drama) => drama !== null);
  if (rows.length > 0 && dramas.length === 0) {
    throw new Error("红果题材未返回可识别的剧集");
  }
  let more = data.has_more === true;
  let next = parseInteger(mapString(data, "offset"));
  if (Number.isNaN(next) || next <= cursor.offset) {
    next = cursor.offset + rows.length;
    more = more && rows.length > 0;
  }
  cacheWrite("tagCursor:" + category, { page, offset: next, session: mapString(data, "session_id") }, 30 * minuteMs);
  return { items: dramas, hasMore: more };
}

function chapterOf(seriesId, videoId, index) {
  return {
    id: host.chapterId(seriesId, videoId), source: host.source, title: "第" + index + "集",
    videoUrl: cencScheme + videoId, currentEpisode: index,
  };
}

function parseAppDetail(result, seriesId) {
  const detail = nested(result, "data", "video_data");
  if (mapString(detail, "series_id_str", "series_id") !== seriesId) {
    throw new Error("红果 App 未返回所请求的剧集");
  }
  const drama = dramaFromRow(detail, "短剧");
  const seenVideos = new Set();
  const seenEpisodes = new Set();
  let chapters = [];
  for (const video of anyList(detail.video_list)) {
    const videoId = mapString(video, "vid");
    const index = parseInteger(mapString(video, "vid_index"));
    if (Number.isNaN(index) || index < 1 || !numericId(videoId)) {
      throw new Error("红果 App 分集编号或视频 ID 无效");
    }
    const identifier = mapString(video, "series_id");
    if (identifier !== "" && identifier !== seriesId) {
      throw new Error("红果 App 返回了其他剧集的分集");
    }
    if (seenVideos.has(videoId) || seenEpisodes.has(index)) {
      throw new Error("红果 App 返回了重复分集");
    }
    seenVideos.add(videoId);
    seenEpisodes.add(index);
    const chapter = chapterOf(seriesId, videoId, index);
    if (typeof video.vertical === "boolean") {
      chapter.vertical = video.vertical;
    }
    chapters.push(chapter);
  }
  chapters = stableSort(chapters, (left, right) => left.currentEpisode < right.currentEpisode);
  const total = parseInteger(mapString(detail, "episode_cnt"));
  if (chapters.length === 0 || total > chapters.length) {
    throw new Error("红果 App 未返回完整分集，已尝试其他详情入口");
  }
  chapters.forEach((chapter, index) => {
    if (chapter.currentEpisode !== index + 1) {
      throw new Error("红果 App 分集列表不连续");
    }
  });
  return { drama, chapters };
}

function appDetail(seriesId) {
  if (!numericId(seriesId)) {
    throw new Error("红果剧集 ID 无效");
  }
  const cached = cacheRead("detail:" + seriesId);
  if (cached !== null) {
    return cached;
  }
  const result = appRequest("POST", paths.videoDetail, null, { series_id: seriesId });
  const entry = parseAppDetail(result, seriesId);
  cacheWrite("detail:" + seriesId, entry, 5 * minuteMs);
  return entry;
}

function webChapters(sourceId) {
  const body = fetchSiteText(siteBaseUrl + "/detail?series_id=" + queryEscape(sourceId));
  const page = routerLoaderMap(parseRouterData(body), "detail_page", "detail_");
  const detail = nested(page, "seriesDetail");
  if (isEmptyRecord(detail)) {
    throw new Error("hongguo detail is empty");
  }
  const title = firstNonEmpty(mapString(detail, "series_name", "series_title", "name"), sourceId);
  const chapters = [];
  anyList(detail.vid_list).forEach((value, index) => {
    const videoId = value === null || value === undefined ? "" : String(value).trim();
    if (videoId !== "") {
      chapters.push(chapterOf(sourceId, videoId, index + 1));
    }
  });
  if (chapters.length === 0) {
    throw new Error("红果详情没有返回剧集 ID");
  }
  return { title, chapters };
}

function detail(sourceId) {
  if (sourceId.startsWith(bookPrefix)) {
    return audioDetail(sourceId.slice(bookPrefix.length));
  }
  const trimmed = sourceId.trim();
  const seriesId = trimmed.startsWith(legacySeriesPrefix) ? trimmed.slice(legacySeriesPrefix.length) : trimmed;
  if (seriesId === "") {
    throw new Error("empty hongguo sourceID");
  }
  let title;
  let chapters;
  try {
    const entry = appDetail(seriesId);
    title = displayTitle(entry.drama || {});
    chapters = entry.chapters;
  } catch (appError) {
    try {
      const web = webChapters(seriesId);
      title = web.title;
      chapters = web.chapters;
    } catch (webError) {
      throw new Error("App 详情失败: " + message(appError) + "；网页详情失败: " + message(webError));
    }
  }
  let drama = { id: host.dramaId(sourceId), title, source: host.source };
  const fresh = cacheRead("detail:" + splitDramaId(drama.id)[1]);
  if (fresh !== null && fresh.drama) {
    drama = mergeDramaMetadata(fresh.drama, drama);
  }
  return { drama, chapters };
}

function resolveMedia(task) {
  const chapter = task.chapter;
  if (chapter.videoUrl.startsWith(audioScheme)) {
    return resolveAudioMedia(task);
  }
  if (chapter.videoUrl.startsWith(cencScheme)) {
    return resolveVideoMedia(task);
  }
  return host.finishMedia({ url: chapter.videoUrl, referer: firstNonEmpty(chapter.referer, siteBaseUrl + "/") });
}

function resolveVideoMedia(task) {
  const [source, seriesId] = splitDramaId(task.dramaId);
  if (source !== host.source || seriesId === "") {
    throw new Error("红果章节缺少剧 ID，请刷新剧库后重新加入队列");
  }
  const videoId = task.chapter.videoUrl.slice(cencScheme.length);
  if (!numericId(videoId) || !numericId(seriesId)) {
    throw new Error("红果章节 ID 无效，请重新获取章节");
  }
  let nativeError;
  try {
    return appMedia(videoId);
  } catch (error) {
    nativeError = error;
  }
  try {
    return webMedia(seriesId, videoId);
  } catch (pageError) {
    throw new Error("红果 App 取流失败：" + message(nativeError) + "；网页取流失败：" + message(pageError));
  }
}

function appMedia(videoId) {
  if (!numericId(videoId)) {
    throw new Error("红果视频 ID 无效");
  }
  let lastError;
  for (const helper of [false, true]) {
    try {
      return fetchAppMedia(videoId, helper);
    } catch (error) {
      if (!error.noCompatibleMedia) {
        throw error;
      }
      lastError = error;
    }
  }
  const [rejected] = deviceOf(currentState(), true);
  try {
    ensureDevice(true, rejected);
  } catch (rotateError) {
    throw new Error(message(lastError) + "；更换辅助设备也没有成功：" + message(rotateError));
  }
  return fetchAppMedia(videoId, true);
}

function fetchAppMedia(videoId, helper) {
  const payload = {
    biz_param: {
      detail_page_version: 0, device_level: 3, disable_digg_stat: false, disable_video_relate_book: false,
      need_all_video_definition: true, need_mp4_align: false, use_os_player: false, use_server_dns: false, video_platform: 1024,
    },
    mixed_video_id_map: { "1004": [videoId] }, dr_scene: "player",
  };
  const result = appRequest("POST", paths.videoModel, null, payload, { helper });
  const entries = nested(result, "data");
  const data = nested(isRecord(entries["1004"]) ? entries["1004"] : entries, videoId);
  if (isEmptyRecord(data)) {
    throw new Error("红果 App 未返回所请求的分集播放信息");
  }
  let model = isRecord(data.video_model) ? data.video_model : null;
  if (typeof data.video_model === "string" && data.video_model !== "") {
    let encoded = data.video_model;
    const decoded = decodeBase64Text(encoded);
    if (decoded !== null && decoded !== "") {
      encoded = decoded;
    }
    try {
      model = parseJson(encoded);
    } catch (error) {
      model = undefined;
    }
    if (!isRecord(model) && model !== null) {
      throw new Error("红果 App 播放信息格式异常");
    }
  }
  if (isEmptyRecord(model) && anyList(data.video_list).length > 0) {
    model = { video_list: data.video_list, video_duration: data.video_duration, duration: data.duration };
  }
  return selectAppMedia(model || {});
}

function selectAppMedia(model) {
  let variants = anyList(model.video_list);
  if (isRecord(model.video_list) && variants.length === 0) {
    variants = Object.keys(model.video_list).sort().map((key) => model.video_list[key]);
  }
  const duration = parseNumber(mapString(model, "video_duration", "duration"));
  const durationMs = Number.isFinite(duration) ? Math.trunc(duration * secondMs) : 0;
  let keyError = null;
  let unsupported = 0;
  let unaddressed = 0;
  let choices = [];
  for (const variant of variants) {
    const meta = nested(variant, "video_meta");
    const codec = mapString(meta, "codec_type").toLowerCase();
    if (codec === "bytevc2" || mapString(variant, "gear_des_key").toLowerCase().includes("bytevc2")) {
      unsupported++;
      continue;
    }
    const addresses = mediaAddresses(variant);
    if (addresses.length === 0) {
      unaddressed++;
      continue;
    }
    const media = { referer: mediaReferer, durationMs };
    const encryption = nested(variant, "encrypt_info");
    const spade = mapString(encryption, "spade_a");
    if (spade !== "" || encryption.encrypt === true || mapString(encryption, "encryption_method") === "cenc-aes-ctr") {
      try {
        media.cencKey = contentKey(spade);
      } catch (error) {
        keyError = error;
        continue;
      }
    }
    let height = parseInteger(mapString(meta, "vheight"));
    if (Number.isNaN(height)) {
      height = 0;
    }
    const definitionMatch = mapString(meta, "definition").match(/[0-9]+/);
    const definition = definitionMatch ? parseInteger(definitionMatch[0]) : NaN;
    const width = parseInteger(mapString(meta, "vwidth"));
    if (definition > 0) {
      height = definition;
    } else if (width > 0 && (height === 0 || width < height)) {
      height = width;
    }
    media.quality = height;
    const score = height * 10 + (codec === "h264" || codec === "avc1" ? 1 : 0);
    for (const address of addresses) {
      choices.push({ media: Object.assign({}, media, { url: address }), score });
    }
  }
  if (choices.length > 0) {
    choices = stableSort(choices, (left, right) => left.score > right.score);
    return Object.assign({}, choices[0].media, { variants: choices.map((choice) => choice.media) });
  }
  if (keyError !== null) {
    throw new Error("红果 App 媒体密钥不可用: " + message(keyError));
  }
  const noMedia = (detail) => failure("红果 App 未返回兼容的媒体：" + detail, { noCompatibleMedia: true });
  if (variants.length === 0) {
    throw noMedia("没有返回任何线路");
  }
  if (unsupported === 0) {
    throw noMedia("返回的线路都没有播放地址");
  }
  if (unaddressed === 0) {
    throw noMedia("已跳过不支持的编码");
  }
  throw noMedia("已跳过不支持的编码，其余线路没有播放地址");
}

function webMedia(seriesId, videoId) {
  const body = fetchSiteText(siteBaseUrl + "/player/" + encodeURIComponent(seriesId) + "/" + encodeURIComponent(videoId));
  const page = routerLoaderMap(parseRouterData(body), "player_", "player_page");
  if (mapString(page, "vid") !== videoId || mapString(page, "series_id") !== seriesId) {
    throw new Error("红果未返回所请求的剧集，可能仅允许网页试看；请在站点确认该集的访问权限");
  }
  const info = nested(page, "video_player_info");
  const addresses = mediaAddresses(info);
  if (addresses.length === 0) {
    throw new Error("红果该集未提供公开播放地址，可能需要登录或 App 授权；不会将试看集冒充该集下载");
  }
  const duration = parseNumber(mapString(info, "duration"));
  const durationMs = Number.isFinite(duration) ? Math.trunc(duration * secondMs) : 0;
  const referer = siteBaseUrl + "/";
  return {
    url: addresses[0], referer, durationMs,
    variants: addresses.map((address) => ({ url: address, referer, durationMs })),
  };
}

function fetchSuggestionRecords(query, count, deadline) {
  const timeout = Math.min(suggestionTimeoutMs, remainingMs(deadline));
  if (timeout <= 0) {
    throw timeoutError();
  }
  let response;
  try {
    response = host.fetch({
      method: "GET",
      url: siteBaseUrl + "/incent_resource/suggestion?" + encodeQuery({ app_id: "8662", query, count: String(count) }),
      limit: 256 * 1024, timeoutMs: timeout, followRedirects: true,
      headers: { "User-Agent": webUserAgent, Referer: siteBaseUrl + "/", Accept: "application/json", "Accept-Language": "zh-CN,zh;q=0.9" },
    });
  } catch (error) {
    if (error.oversized) {
      throw new Error("红果搜索联想响应过大");
    }
    throw error;
  }
  let result;
  try {
    result = parseJson(response.body);
  } catch (error) {
    result = null;
  }
  if (!isRecord(result)) {
    throw new Error("红果搜索联想未返回有效数据");
  }
  const items = Array.isArray(result.suggest_list) ? result.suggest_list : nested(result, "data").suggest_list;
  if (!Array.isArray(items)) {
    throw new Error("红果搜索联想未返回有效数据");
  }
  return items.filter(isRecord);
}

function fetchSearchNames(keyword, deadline) {
  const dramas = [];
  for (const record of fetchSuggestionRecords(keyword, searchNameCount, deadline)) {
    const videoData = isRecord(record.video_data) ? record.video_data : null;
    if (record.word_type !== "short_play_name" || !numericId(mapString(videoData, "series_id_str", "series_id"))) {
      continue;
    }
    const drama = dramaFromRow({ video_data: videoData, name: record.name, keyword: record.keyword }, "短剧");
    if (drama !== null && displayTitle(drama) !== drama.sourceId) {
      dramas.push(drama);
    }
  }
  return dramas;
}

function fetchSearchPage(keyword, page, deadline) {
  const offset = String((page - 1) * searchPageSize);
  const query = { query: keyword, offset, count: String(searchPageSize), tab_type: searchSeriesTab };
  if (page > 1) {
    query.passback = offset;
    const searchId = host.cacheGet("searchId:" + keyword);
    if (searchId !== null) {
      query.search_id = searchId;
    }
  }
  const result = appRequest("GET", paths.searchTab, query, null, { deadline });
  let tab = null;
  for (const item of anyList(result.search_tabs)) {
    if (mapString(item, "tab_type") === searchSeriesTab) {
      tab = item;
    }
  }
  if (tab === null) {
    throw new Error("红果搜索未返回有效结果");
  }
  const searchId = mapString(tab, "search_id");
  if (page === 1 && searchId !== "") {
    host.cacheSet("searchId:" + keyword, searchId, 30 * minuteMs);
  }
  const cells = anyList(tab.data);
  const items = [];
  const seen = new Set();
  for (const cell of cells) {
    for (const video of anyList(isRecord(cell) ? cell.video_data : null)) {
      const drama = dramaFromRow({ video_data: video }, "短剧");
      if (drama !== null && !seen.has(drama.id)) {
        seen.add(drama.id);
        items.push(drama);
      }
    }
  }
  if (cells.length > 0 && items.length === 0) {
    throw new Error("红果搜索结果中没有可识别的剧集");
  }
  return { items, hasMore: tab.has_more === true };
}

function mergeSearchDramas(dramas, batch) {
  const positions = new Map();
  dramas.forEach((drama, index) => positions.set(drama.id, index));
  for (const drama of batch) {
    if (!drama.id) {
      continue;
    }
    if (positions.has(drama.id)) {
      const index = positions.get(drama.id);
      dramas[index] = mergeDramaMetadata(dramas[index], drama);
    } else {
      positions.set(drama.id, dramas.length);
      dramas.push(drama);
    }
  }
  return dramas;
}

function titleSearchRank(title, query) {
  const words = query.normalize("NFKC").split(/[\s\p{P}]+/u).filter((word) => word !== "");
  query = searchText(query);
  title = searchText(title);
  if (title === query) {
    return 0;
  }
  if (title.startsWith(query)) {
    return 1;
  }
  if (title.includes(query)) {
    return 2;
  }
  const matches = words.filter((word) => title.includes(searchText(word))).length;
  return words.length > 0 && matches === words.length ? 3 : 4;
}

function parseSeason(title) {
  title = title.trim().normalize("NFKC");
  const match = seasonSuffixPattern.exec(title);
  if (!match) {
    return null;
  }
  const base = title.slice(0, match.index).replace(/[\s\p{P}]+$/u, "");
  const label = match[1];
  const unit = match[2];
  let number;
  if (/^[0-9]+$/.test(label)) {
    number = parseInt(label, 10);
  } else {
    const digits = { 零: 0, 〇: 0, 一: 1, 二: 2, 两: 2, 兩: 2, 三: 3, 四: 4, 五: 5, 六: 6, 七: 7, 八: 8, 九: 9 };
    number = 0;
    if (!/[十百]/.test(label)) {
      for (const character of label) {
        if (!(character in digits)) {
          return null;
        }
        number = number * 10 + digits[character];
        if (number > seasonLimit) {
          return null;
        }
      }
    } else {
      let digit = 0;
      let previous = 1000;
      for (const character of label) {
        if (character in digits) {
          digit = digit * 10 + digits[character];
          continue;
        }
        const value = character === "百" ? 100 : 10;
        if (value >= previous || digit > 9) {
          return null;
        }
        number += Math.max(digit, 1) * value;
        digit = 0;
        previous = value;
      }
      number += digit;
    }
  }
  if (base === "" || number < 1 || number > seasonLimit) {
    return null;
  }
  return { base, number, unit, label };
}

function chineseSeason(number) {
  const digits = Array.from("零一二三四五六七八九");
  if (number < 10) {
    return digits[number];
  }
  if (number < 100) {
    let prefix = number >= 20 ? digits[Math.floor(number / 10)] : "";
    prefix += "十";
    if (number % 10 !== 0) {
      prefix += digits[number % 10];
    }
    return prefix;
  }
  let prefix = digits[Math.floor(number / 100)] + "百";
  const rest = number % 100;
  if (rest === 0) {
    return prefix;
  }
  if (rest < 10) {
    prefix += "零";
  } else if (rest < 20) {
    prefix += "一";
  }
  return prefix + chineseSeason(rest);
}

function addToSeries(series, drama) {
  const parsed = parseSeason(displayTitle(drama));
  let season = parsed === null ? 0 : parsed.number;
  if (season === 0 && searchText(displayTitle(drama)) === series.key) {
    season = 1;
  } else if (season === 0 || parsed.unit !== series.unit || searchText(parsed.base) !== series.key) {
    return false;
  }
  series.known.add(season);
  series.maximum = Math.max(series.maximum, season);
  if (parsed !== null && parsed.label !== "") {
    series.labels.set(season, parsed.label);
  }
  return true;
}

function seriesGroups(keyword, dramas) {
  if (parseSeason(keyword) !== null) {
    return [];
  }
  const query = searchText(keyword);
  const groups = [];
  const byKey = new Map();
  for (const drama of dramas) {
    const parsed = parseSeason(displayTitle(drama));
    if (parsed === null) {
      continue;
    }
    const key = searchText(parsed.base);
    if (!key.includes(query)) {
      continue;
    }
    const groupKey = key + ":" + parsed.unit;
    if (!byKey.has(groupKey)) {
      const series = { title: parsed.base, key, unit: parsed.unit, maximum: 0, known: new Set(), labels: new Map() };
      byKey.set(groupKey, series);
      groups.push(series);
    }
  }
  let incomplete = [];
  for (const group of groups) {
    for (const drama of dramas) {
      addToSeries(group, drama);
    }
    if (group.known.size >= 2 && group.known.size < group.maximum) {
      incomplete.push(group);
    }
  }
  incomplete = stableSort(incomplete, (left, right) => {
    const leftRank = titleSearchRank(left.title, query);
    const rightRank = titleSearchRank(right.title, query);
    return leftRank !== rightRank ? leftRank < rightRank : left.known.size > right.known.size;
  });
  return incomplete;
}

function nextSeriesQuery(series, attempted) {
  for (let season = 1; season <= series.maximum; season++) {
    if (series.known.has(season)) {
      continue;
    }
    let nearest = 0;
    let distance = seasonLimit + 1;
    for (let known = 1; known <= series.maximum; known++) {
      const delta = Math.abs(known - season);
      if (series.labels.get(known) && delta < distance) {
        nearest = known;
        distance = delta;
      }
    }
    let labels = [chineseSeason(season), String(season)];
    if (/^[+-]?\d+$/.test(series.labels.get(nearest) || "")) {
      labels = [labels[1], labels[0]];
    }
    const queries = season === 1 ? [series.title] : [];
    for (const label of labels) {
      queries.push(series.title + "第" + label + series.unit);
    }
    for (const query of queries) {
      let valid = true;
      try {
        searchKeyword(query);
      } catch (error) {
        valid = false;
      }
      if (valid && !attempted.has(query)) {
        return query;
      }
    }
  }
  return "";
}

function completeSearchSeasons(keyword, entry, deadline) {
  const groups = seriesGroups(keyword, entry.items);
  if (groups.length === 0) {
    return false;
  }
  const budget = Math.min(searchSeasonTimeoutMs, remainingMs(deadline) - 100);
  if (budget <= 0) {
    return true;
  }
  const seasonDeadline = Date.now() + budget;
  const attempted = new Set([keyword]);
  let requests = 0;
  for (const group of groups) {
    while (requests < searchSeasonQueries) {
      const query = nextSeriesQuery(group, attempted);
      if (query === "") {
        break;
      }
      attempted.add(query);
      requests++;
      let names;
      try {
        names = fetchSearchNames(query, seasonDeadline);
      } catch (error) {
        return true;
      }
      const matches = names.filter((drama) => addToSeries(group, drama));
      if (matches.length > 0) {
        entry.items = mergeSearchDramas(entry.items, matches);
      }
    }
  }
  return groups.some((group) => group.known.size < group.maximum);
}

function fetchVideoSearch(keyword) {
  const deadline = Date.now() + searchTimeoutMs;
  let names = [];
  let namesError = null;
  try {
    names = fetchSearchNames(keyword, deadline);
  } catch (error) {
    namesError = error;
  }
  if (remainingMs(deadline) <= 0) {
    if (names.length > 0) {
      return { items: names, hasMore: false, warning: "搜索已到时限，已保留名称匹配结果，可重试" };
    }
    throw namesError || timeoutError();
  }
  let page = { items: [], hasMore: false };
  let pageError = null;
  try {
    page = fetchSearchPage(keyword, 1, Math.min(deadline, Date.now() + searchPageTimeoutMs));
  } catch (error) {
    pageError = error;
  }
  if ((pageError !== null && namesError !== null) || (page.items.length + names.length === 0 && (pageError !== null || namesError !== null))) {
    throw joinErrors(pageError, namesError);
  }
  const entry = { items: mergeSearchDramas(mergeSearchDramas([], page.items), names), hasMore: page.hasMore, warning: "" };
  const seasonsLimited = completeSearchSeasons(keyword, entry, deadline) || remainingMs(deadline) <= 0;
  entry.items = stableSort(entry.items, (left, right) => {
    const leftTitle = displayTitle(left);
    const rightTitle = displayTitle(right);
    const leftRank = titleSearchRank(leftTitle, keyword);
    const rightRank = titleSearchRank(rightTitle, keyword);
    if (leftRank !== rightRank) {
      return leftRank < rightRank;
    }
    const leftSeason = parseSeason(leftTitle);
    const rightSeason = parseSeason(rightTitle);
    if (leftSeason !== null && rightSeason !== null && leftSeason.unit === rightSeason.unit && searchText(leftSeason.base) === searchText(rightSeason.base)) {
      return leftSeason.number < rightSeason.number;
    }
    return false;
  });
  if (pageError !== null) {
    entry.warning = "红果综合搜索暂不可用，已保留名称匹配结果，可重试";
  } else if (namesError !== null) {
    entry.warning = "红果名称检索暂不可用，结果可能缺少部分剧集，可重试";
  }
  if (seasonsLimited) {
    entry.warning += (entry.warning !== "" ? "；" : "") + "部分季数暂未补齐，已保留当前结果，可重试";
  }
  return entry;
}

function searchVideo(page, keyword) {
  if (page > 1) {
    return Object.assign(fetchSearchPage(keyword, page), { warning: "" });
  }
  const cached = cacheRead("search:" + keyword);
  if (cached !== null) {
    return cached;
  }
  const entry = fetchVideoSearch(keyword);
  if (entry.warning === "") {
    cacheWrite("search:" + keyword, entry, 5 * minuteMs);
  }
  return entry;
}

function search(page, query) {
  page = Math.max(page, 1);
  const keyword = searchKeyword(query);
  let audio = null;
  let audioError = null;
  try {
    audio = searchAudio(page, query, Date.now() + audioSearchTimeoutMs);
  } catch (error) {
    audioError = error;
  }
  let video = null;
  let videoError = null;
  try {
    video = searchVideo(page, keyword);
  } catch (error) {
    videoError = error;
  }
  if (video === null && audio === null) {
    throw videoError;
  }
  const warnings = [];
  if (video !== null && video.warning !== "") {
    warnings.push(video.warning);
  }
  if (videoError !== null) {
    warnings.push("红果短剧搜索暂不可用：" + message(videoError));
  }
  if (audioError !== null) {
    warnings.push("红果听书搜索暂不可用：" + message(audioError));
  }
  return {
    items: (video === null ? [] : video.items).concat(audio === null ? [] : audio.items),
    hasMore: (video !== null && video.hasMore) || (audio !== null && audio.hasMore),
    warning: warnings.join("；"),
  };
}

function suggestions(query) {
  const keyword = searchKeyword(query);
  const cached = cacheRead("suggest:" + keyword);
  if (cached !== null) {
    return cached;
  }
  const names = [];
  const seen = new Set();
  for (const item of fetchSuggestionRecords(keyword, suggestionLimit, Date.now() + suggestionTimeoutMs)) {
    let name;
    try {
      name = searchKeyword(typeof item.name === "string" ? item.name : "");
    } catch (error) {
      continue;
    }
    const key = name.toLowerCase();
    if (seen.has(key)) {
      continue;
    }
    seen.add(key);
    names.push(name);
    if (names.length === suggestionLimit) {
      break;
    }
  }
  cacheWrite("suggest:" + keyword, names, 2 * minuteMs);
  return names;
}

function searchScore(dramaId, title) {
  let keyword;
  try {
    keyword = searchKeyword(title);
  } catch (error) {
    return "";
  }
  try {
    const page = fetchSearchPage(keyword, 1, Date.now() + searchPageTimeoutMs);
    const found = page.items.find((drama) => drama.id === dramaId);
    return found ? found.score : "";
  } catch (error) {
    return "";
  }
}

function seasonPackBody(ids, fields) {
  return '{"book_pack_channel":"inner_feed_detail","req_ids":[' + ids.join(",") + '],"req_fields":' + JSON.stringify(fields) + "}";
}

function seasonDrama(sourceId, deadline) {
  let entry;
  try {
    entry = appDetail(sourceId);
  } catch (error) {
    return null;
  }
  const drama = Object.assign({}, entry.drama);
  if (!drama.onlineDate && remainingMs(deadline) > 0) {
    try {
      drama.onlineDate = parseSortDetail(fetchSiteText(siteBaseUrl + "/detail?series_id=" + queryEscape(sourceId)), sourceId).onlineDate;
    } catch (error) {}
  }
  return drama;
}

function seasonPack(ids) {
  let result;
  try {
    result = appRequest("POST", paths.seriesPack, null, seasonPackBody(ids, [
      "series_id", "series_title", "series_cover", "series_intro", "episode_cnt", "series_status", "category_schema", "series_play_cnt", "publish_time",
    ]));
  } catch (error) {
    return {};
  }
  const dramas = {};
  for (const id of ids) {
    const row = nested(result, "data", id);
    const base = nested(row, "base_info");
    if (mapString(base, "series_id") !== id || mapString(base, "series_title") === "") {
      continue;
    }
    const fields = Object.assign({}, base, { series_play_cnt: nested(row, "stat_info").series_play_cnt });
    const drama = dramaFromRow(fields, "短剧");
    if (drama !== null) {
      drama.onlineDate = timestampDate(mapString(base, "publish_time"));
      dramas[id] = drama;
    }
  }
  return dramas;
}

function seasons(sourceId) {
  if (sourceId.startsWith(bookPrefix)) {
    return [];
  }
  if (!numericId(sourceId) || BigInt(sourceId) > 9223372036854775807n) {
    throw new Error("红果剧集 ID 无效");
  }
  const cached = cacheRead("seasons:" + sourceId);
  if (cached !== null) {
    return cached;
  }
  const deadline = Date.now() + seasonTimeoutMs;
  const result = appRequest("POST", paths.seriesPack, null, seasonPackBody([sourceId], [
    "album_id", "album_title", "album_serial_count", "series_in_album_order", "album_series_ids",
  ]), { deadline });
  const ids = [];
  for (const value of anyList(nested(result, "data", sourceId, "album_info").album_series_ids)) {
    const id = typeof value === "number" && Number.isInteger(value) ? String(value) : value;
    if (numericId(id)) {
      ids.push(id);
    }
  }
  if (ids.length < 2 || ids.length > seriesSeasonLimit) {
    return [];
  }
  const packed = seasonPack(ids);
  const found = [];
  ids.forEach((id, index) => {
    let drama = packed[id] || null;
    if (drama === null && remainingMs(deadline) > 0) {
      drama = seasonDrama(id, deadline);
    }
    if (drama !== null) {
      found.push({ number: index + 1, drama });
    }
  });
  if (found.length < 2) {
    return [];
  }
  if (found.length === ids.length) {
    for (const season of found) {
      cacheWrite("seasons:" + season.drama.sourceId, found, 30 * minuteMs);
    }
  }
  return found;
}

function recommendationError() {
  return new Error("推荐分类或分页参数无效，请重新获取");
}

function validateRecommendation(query) {
  const known = genres.some((genre) => genre.key === query.genre) || recommendationFeeds.some((feed) => feed.key === query.genre);
  if (!known || query.offset < 0 || query.offset > 1000000 || query.sessionId.length > 4096 || /[\r\n\x00]/.test(query.sessionId) || query.seen.length > 540 ||
    (query.cellId !== "" && !numericId(query.cellId)) || (query.showType !== "" && !numericId(query.showType))) {
    throw recommendationError();
  }
  for (const id of query.seen) {
    if (!numericId(id.replace(/^hongguo:/, ""))) {
      throw new Error("推荐分页含无效剧集 ID");
    }
  }
}

function recommendationQuery(genre, cursor, seen) {
  const query = { genre, offset: 0, sessionId: "", cellId: "", showType: "", seen: [] };
  if (cursor !== null && cursor !== undefined) {
    if (!isRecord(cursor)) {
      throw recommendationError();
    }
    query.genre = "";
    for (const key of ["genre", "sessionId", "cellId", "showType"]) {
      if (cursor[key] !== undefined && cursor[key] !== null) {
        if (typeof cursor[key] !== "string") {
          throw recommendationError();
        }
        query[key] = cursor[key];
      }
    }
    if (cursor.offset !== undefined && cursor.offset !== null) {
      if (!Number.isInteger(cursor.offset)) {
        throw recommendationError();
      }
      query.offset = cursor.offset;
    }
    if (cursor.seen !== undefined && cursor.seen !== null) {
      if (!Array.isArray(cursor.seen) || cursor.seen.some((id) => typeof id !== "string")) {
        throw recommendationError();
      }
      query.seen = cursor.seen;
    }
    if (query.genre !== genre) {
      throw recommendationError();
    }
  }
  if (Array.isArray(seen)) {
    query.seen = seen;
  }
  validateRecommendation(query);
  return query;
}

function validRecommendation(genre, cursor) {
  recommendationQuery(genre, cursor, null);
  return null;
}

function recommendations(genre, cursor, seen) {
  const query = recommendationQuery(genre, cursor, seen);
  const page = fetchRecommendations(query);
  return {
    items: page.items,
    cursor: { genre, offset: page.nextOffset, sessionId: page.sessionId || query.sessionId, cellId: page.cellId || "", showType: page.showType || "", seen: null },
    hasMore: page.hasMore,
  };
}

function fetchRecommendations(query) {
  const feed = recommendationFeeds.find((item) => item.key === query.genre);
  if (feed) {
    return feedRecommendations(query, feed.tabType, feed.bottomTab);
  }
  const genre = genres.find((item) => item.key === query.genre);
  const seen = new Set();
  const filterIds = [];
  for (const raw of query.seen) {
    const id = raw.replace(/^hongguo:/, "");
    if (!seen.has(id)) {
      filterIds.push(id);
      seen.add(id);
    }
  }
  const payload = catalogPayload(genre.scene, query.genre, query.offset, query.sessionId, [], filterIds.join(","));
  const result = appRequest("POST", paths.landpage, null, payload);
  const data = nested(result, "data");
  const rows = data.video_data;
  const hasMore = data.has_more;
  const next = parseInteger(mapString(data, "next_offset"));
  if (!Array.isArray(rows) || typeof hasMore !== "boolean" || (hasMore && Number.isNaN(next))) {
    throw new Error("红果推荐数据格式异常，已保留上次位置");
  }
  const items = [];
  let validRows = 0;
  for (const row of rows) {
    const drama = dramaFromRow(row, genre.name);
    if (drama === null) {
      continue;
    }
    validRows++;
    if (!seen.has(drama.sourceId)) {
      seen.add(drama.sourceId);
      items.push(drama);
    }
  }
  if (rows.length > 0 && validRows === 0) {
    throw new Error("红果推荐未返回可识别的剧集");
  }
  if (hasMore && (next <= query.offset || next > 1000000 || items.length === 0)) {
    throw new Error("红果推荐分页未前进，可重试或重新获取");
  }
  let nextOffset = Number.isNaN(next) ? 0 : next;
  if (!hasMore && (nextOffset < query.offset || nextOffset > 1000000)) {
    nextOffset = query.offset;
  }
  const sessionId = mapString(data, "session_id");
  if (sessionId.length > 4096 || /[\r\n\x00]/.test(sessionId)) {
    throw new Error("红果推荐分页标记无效");
  }
  return { items, nextOffset, hasMore, sessionId, cellId: "", showType: "" };
}

function fetchCellPage(page, tabType, offset, helper) {
  const extra = {
    cell_id: page.cellId, change_type: "0", offset: String(offset), limit: "10", session_id: page.sessionId,
    tab_type: tabType, client_req_type: "2", show_type: page.showType,
  };
  const result = appRequest("GET", paths.bookmallCellChange, extra, null, { helper });
  const data = nested(result, "data");
  const hasMore = data.has_more;
  const next = parseInteger(mapString(data, "next_offset"));
  if (typeof hasMore !== "boolean" || (hasMore && (Number.isNaN(next) || next <= offset))) {
    throw new Error("红果推荐数据格式异常，已保留上次位置");
  }
  return { cards: anyList(nested(data, "cell_view").cell_data), next, hasMore, session: mapString(data, "session_id") };
}

function feedRecommendations(query, tabType, bottomTab) {
  const seen = new Set(query.seen.map((id) => id.replace(/^hongguo:/, "")));
  const page = { items: [], nextOffset: query.offset, sessionId: query.sessionId, cellId: query.cellId, showType: query.showType, hasMore: true };
  let validRows = 0;
  for (let attempt = 0; attempt < 3 && page.items.length === 0 && page.hasMore; attempt++) {
    let cards = [];
    if (page.cellId !== "") {
      const helperOffset = page.nextOffset + cellPageSize;
      const before = Object.assign({}, page);
      const primary = fetchCellPage(before, tabType, before.nextOffset, false);
      cards = primary.cards;
      page.hasMore = primary.hasMore;
      page.sessionId = firstNonEmpty(primary.session, page.sessionId);
      if (primary.hasMore) {
        page.nextOffset = primary.next;
      }
      if (primary.hasMore && primary.next === helperOffset) {
        let helperPage = null;
        try {
          helperPage = fetchCellPage(before, tabType, helperOffset, true);
        } catch (error) {}
        if (helperPage !== null) {
          cards = cards.concat(helperPage.cards);
          page.hasMore = helperPage.hasMore;
          if (helperPage.hasMore) {
            page.nextOffset = helperPage.next;
          }
        }
      }
    } else {
      const extra = { tab_type: tabType, offset: String(page.nextOffset), client_req_type: "1" };
      if (bottomTab !== "") {
        extra.bottom_tab_type = bottomTab;
        extra.landing_bottom_tab_type = bottomTab;
      }
      if (page.sessionId !== "") {
        extra.session_id = page.sessionId;
        extra.client_req_type = "2";
      }
      const result = appRequest("GET", paths.bookmallTab, extra, null);
      let tab = null;
      for (const item of anyList(nested(result, "data").tab_item)) {
        if (mapString(item, "tab_type") === tabType) {
          tab = item;
        }
      }
      if (tab === null) {
        throw new Error("红果推荐数据格式异常，已保留上次位置");
      }
      if (page.sessionId === "") {
        page.sessionId = mapString(tab, "session_id");
      }
      page.nextOffset++;
      for (const cell of anyList(tab.cell_data)) {
        cards = cards.concat(anyList(isRecord(cell) ? cell.cell_data : null));
        const id = mapString(cell, "cell_id");
        const offset = parseInteger(mapString(cell, "next_offset"));
        if (offset > 0 && mapString(cell, "show_type") === doubleColumnShowType && numericId(id)) {
          page.cellId = id;
          page.showType = doubleColumnShowType;
          page.nextOffset = offset;
        }
      }
    }
    for (const card of cards) {
      for (const video of anyList(isRecord(card) ? card.video_data : null)) {
        const row = isRecord(video) && !isEmptyRecord(video.video_detail) ? video.video_detail : video;
        const drama = dramaFromRow(row, "");
        if (drama === null) {
          continue;
        }
        validRows++;
        if (!seen.has(drama.sourceId)) {
          seen.add(drama.sourceId);
          page.items.push(drama);
        }
      }
    }
  }
  if (page.sessionId.length > 4096 || /[\r\n\x00]/.test(page.sessionId)) {
    throw new Error("红果推荐分页标记无效");
  }
  if (!page.hasMore) {
    return page;
  }
  if (validRows === 0) {
    throw new Error("红果推荐未返回可识别的剧集");
  }
  if (page.items.length === 0 || page.nextOffset > 1000000) {
    throw new Error("红果推荐分页未前进，可重试或重新获取");
  }
  return page;
}

function danmakuIds(task) {
  const [source, seriesId] = splitDramaId(task.dramaId);
  const chapter = task.chapter || {};
  if (source !== host.source || chapter.source !== host.source || typeof chapter.videoUrl !== "string" || !chapter.videoUrl.startsWith(cencScheme)) {
    return null;
  }
  const videoId = chapter.videoUrl.slice(cencScheme.length);
  return numericId(seriesId) && numericId(videoId) ? { series: seriesId, video: videoId } : null;
}

function danmaku(seriesId, videoId, start, duration) {
  if (!numericId(seriesId) || !numericId(videoId) || start < 0 || duration <= start || duration > danmakuMaxDurationMs) {
    throw new Error("弹幕请求参数无效");
  }
  const key = "danmaku:" + seriesId + ":" + videoId + ":" + start + ":" + duration;
  const cached = cacheRead(key);
  if (cached !== null) {
    if (cached.error) {
      throw new Error(cached.error);
    }
    return cached.page;
  }
  const body = {
    comment_source: 601, server_channel: 1000, group_id: videoId, group_type: 30,
    comment_type: 20, sort: 1, count: 90, cursor: "", aid: 8662, compliance_status: 0,
    business_param: { book_id: seriesId, start_offset_time: start, playlet_item_duration: duration, need_danmaku_guide_type: [1, 3, 4, 2] },
  };
  let page;
  try {
    const result = appRequest("POST", "/novel/commentapi/comment/list/" + videoId + "/v1/", null, body, { comment: true, background: true });
    page = parseDanmaku(result, videoId, start, duration);
  } catch (error) {
    cacheWrite(key, { error: message(error) }, 15 * secondMs);
    throw error;
  }
  cacheWrite(key, { page }, 5 * minuteMs);
  return page;
}

function parseDanmaku(result, videoId, start, duration) {
  const data = nested(result, "data");
  const rows = data.data_list;
  const next = parseInteger(mapString(nested(data, "extra"), "next_query_danmaku_list_time"));
  if (!Array.isArray(rows) || Number.isNaN(next) || next <= start || next > danmakuMaxDurationMs) {
    throw new Error("红果弹幕时间段格式无效");
  }
  const page = { episodeId: videoId, items: [], startMs: start, nextMs: Math.min(next, duration), total: 0 };
  const rawCursor = mapString(nested(data, "common_list_info"), "cursor");
  if (rawCursor.length <= 8192) {
    try {
      const cursor = JSON.parse(rawCursor);
      if (isRecord(cursor) && Number.isInteger(cursor.danmaku_count) && cursor.danmaku_count >= 0) {
        page.total = cursor.danmaku_count;
      }
    } catch (error) {}
  }
  const seen = new Set();
  for (const row of rows) {
    const comment = nested(row, "comment");
    const common = nested(comment, "common");
    if (mapString(common, "group_id") !== videoId || mapString(common, "status") !== "1") {
      continue;
    }
    const position = parseInteger(mapString(nested(comment, "expand"), "offset_time"));
    let text = mapString(nested(common, "content"), "text").replace(/[\p{Cc}\u2028\u2029]/gu, " ").trim();
    const id = mapString(comment, "comment_id");
    if (Number.isNaN(position) || position < start || position >= page.nextMs || text === "" || id === "" || id.length > 120 || seen.has(id)) {
      continue;
    }
    const characters = Array.from(text);
    if (characters.length > 180) {
      text = characters.slice(0, 180).join("") + "…";
    }
    seen.add(id);
    page.items.push({ id, text, timeMs: position });
    if (page.items.length === 90) {
      break;
    }
  }
  page.items = stableSort(page.items, (left, right) => left.timeMs < right.timeMs);
  return page;
}

function devices(register) {
  if (register) {
    host.cacheSet("registerPause", null, 0);
    for (const helper of [false, true]) {
      ensureDevice(helper, "");
    }
  }
  const state = currentState();
  return deviceOf(state, false)[2] && deviceOf(state, true)[2];
}

function rankingIncomplete() {
  return failure("红果榜单数据尚未完整返回，请稍后重试", { incomplete: true });
}

function rankingFormat() {
  return new Error("红果榜单格式或分页已变化，请稍后重试");
}

function siteHost(parsed) {
  return parsed.host === "" || parsed.hostname === "hongguoduanju.com" || parsed.hostname === "www.hongguoduanju.com";
}

function rankingUrlPage(address, board) {
  const parsed = parseAddress(address);
  if (parsed === null || parsed.userInfo || parsed.path.replace(/\/+$/, "") !== "/rank/" + board.path || !siteHost(parsed)) {
    return 0;
  }
  const value = queryValue(parsed.query, "page");
  if (value === "") {
    return 1;
  }
  const page = parseInteger(value);
  return page >= 1 && page <= 500 ? page : 0;
}

function rankingDramaId(address) {
  const parsed = parseAddress(address);
  if (parsed === null || parsed.userInfo || parsed.path !== "/detail" || !siteHost(parsed)) {
    return "";
  }
  const id = queryValue(parsed.query, "series_id");
  return numericId(id) ? id : "";
}

function stringField(value) {
  return value === undefined || value === null ? "" : typeof value === "string" ? value : undefined;
}

function integerField(value) {
  return value === undefined || value === null ? 0 : Number.isInteger(value) ? value : undefined;
}

function rankingContent(value) {
  const empty = { success: false, rows: null, page: 0, totalPages: 0 };
  if (value === null || value === undefined) {
    return empty;
  }
  if (!isRecord(value)) {
    return null;
  }
  if (value.isSuccess !== undefined && value.isSuccess !== null && typeof value.isSuccess !== "boolean") {
    return null;
  }
  const content = { success: value.isSuccess === true, rows: null, page: 0, totalPages: 0 };
  if (value.rankList !== undefined && value.rankList !== null) {
    if (!Array.isArray(value.rankList)) {
      return null;
    }
    content.rows = [];
    for (const raw of value.rankList) {
      const row = raw === null ? {} : raw;
      if (!isRecord(row)) {
        return null;
      }
      const parsed = {
        id: stringField(row.id), seriesId: stringField(row.seriesId), rank: integerField(row.rank), title: stringField(row.title),
        heat: stringField(row.heatText), score: stringField(row.scoreText), description: stringField(row.description),
        episodeCount: integerField(row.episodeCount), cover: row.cover, tags: null,
      };
      if (Object.keys(parsed).some((key) => parsed[key] === undefined && key !== "cover")) {
        return null;
      }
      if (row.tags !== undefined && row.tags !== null) {
        if (!Array.isArray(row.tags) || row.tags.some((tag) => tag !== null && typeof tag !== "string")) {
          return null;
        }
        parsed.tags = row.tags.map((tag) => (tag === null ? "" : tag));
      }
      content.rows.push(parsed);
    }
  }
  if (value.pagination !== undefined && value.pagination !== null) {
    if (!isRecord(value.pagination)) {
      return null;
    }
    content.page = integerField(value.pagination.pageNum);
    content.totalPages = integerField(value.pagination.totalPages);
    if (content.page === undefined || content.totalPages === undefined) {
      return null;
    }
  }
  return content;
}

function scriptTags(body) {
  return body.match(/<script\b[^>]*>/gi) || [];
}

function parseMergeLoader(body, loaderKey) {
  for (const tag of scriptTags(body)) {
    if (extractAttr(tag, "data-fn-name") !== "mergeLoaderData" || extractAttr(tag, "data-script-src") !== "modern-run-window-fn") {
      continue;
    }
    let args;
    try {
      args = JSON.parse(extractAttr(tag, "data-fn-args"));
    } catch (error) {
      continue;
    }
    if (!Array.isArray(args) || args.length !== 2 || args[0] !== loaderKey || !Array.isArray(args[1]) || args[1].some((field) => field !== null && !isRecord(field))) {
      continue;
    }
    for (const field of args[1]) {
      if (!isRecord(field) || field.key !== "content" || field.routerDataFnName !== "p") {
        continue;
      }
      const fieldArgs = field.routerDataFnArgs;
      if (!Array.isArray(fieldArgs) || fieldArgs.length !== 1 || typeof fieldArgs[0] !== "string") {
        return { content: rankingContent(null), found: true };
      }
      let content;
      try {
        content = rankingContent(parseJson(fieldArgs[0]));
      } catch (error) {
        content = null;
      }
      return { content: content || rankingContent(null), found: true };
    }
  }
  return { content: null, found: false };
}

function parseRanking(body, board, page) {
  const loaderKey = "rank_" + board.path + "/page";
  const loader = nested(parseRouterData(body), "loaderData", loaderKey);
  if (!isEmptyRecord(loader) && (mapString(loader, "rankKey") !== board.upstreamKey || mapString(loader, "pageNum") !== String(page))) {
    throw rankingFormat();
  }
  let content = null;
  if (!isEmptyRecord(loader.content)) {
    content = rankingContent(loader.content);
    if (content === null) {
      throw rankingFormat();
    }
  } else {
    const merged = parseMergeLoader(body, loaderKey);
    if (merged.found) {
      content = merged.content;
    } else {
      for (const tag of scriptTags(body)) {
        if (extractAttr(tag, "data-fn-name") !== "r" || extractAttr(tag, "data-script-src") !== "modern-run-router-data-fn") {
          continue;
        }
        let args;
        try {
          args = parseJson(extractAttr(tag, "data-fn-args"));
        } catch (error) {
          continue;
        }
        if (!Array.isArray(args) || args.length !== 3 || args[0] !== loaderKey || args[1] !== "content") {
          continue;
        }
        content = rankingContent(args[2]);
        if (content === null) {
          throw rankingFormat();
        }
        break;
      }
    }
  }
  if (content === null || !content.success || content.rows === null) {
    return parseRankingDocument(body, board, page, loader);
  }
  if (content.page !== page || content.totalPages < page || content.totalPages > 500) {
    throw rankingFormat();
  }
  const result = { items: [], totalPages: content.totalPages, hasMore: page < content.totalPages, updatedText: mapString(loader, "updatedText") };
  const seen = new Set();
  let previous = (page - 1) * 20;
  for (const row of content.rows) {
    const id = firstNonEmpty(row.seriesId, row.id);
    if (!numericId(id) || (row.id !== "" && row.seriesId !== "" && row.id !== row.seriesId) || row.title.trim() === "" || row.rank <= previous || row.rank > page * 20 || seen.has(id)) {
      throw rankingFormat();
    }
    seen.add(id);
    previous = row.rank;
    const drama = {
      id: host.dramaId(id), source: host.source, sourceId: id, title: row.title, name: row.title, desc: row.description, intro: row.description,
      tags: row.tags, heat: row.heat, score: row.score.replace(/^评分/, ""), channelName: "红果",
    };
    const cover = coverAddress(coverPathFromAny(row.cover));
    if (cover !== "") {
      drama.cover = cover;
      drama.coverUrl = cover;
    }
    if (row.tags !== null && row.tags.length > 0) {
      drama.categoryName = row.tags[0];
    }
    if (row.episodeCount > 0) {
      drama.totalEpisode = row.episodeCount;
      drama.episodeCount = row.episodeCount;
    }
    result.items.push({ rank: row.rank, drama, metric: row.heat });
  }
  if (result.items.length === 0 && result.hasMore) {
    throw rankingFormat();
  }
  return result;
}

function htmlTree(body) {
  const root = host.parseHtml(body);
  const pending = [root];
  while (pending.length > 0) {
    const node = pending.pop();
    for (const child of node.children || []) {
      child.parent = node;
      pending.push(child);
    }
  }
  return root;
}

function htmlNodes(root, match) {
  const found = [];
  const pending = [root];
  while (pending.length > 0) {
    const node = pending.pop();
    if (match(node)) {
      found.push(node);
    }
    const children = node.children || [];
    for (let index = children.length - 1; index >= 0; index--) {
      pending.push(children[index]);
    }
  }
  return found;
}

function isTextNode(node) {
  return node.tag === undefined && typeof node.text === "string";
}

function htmlAttr(node, name) {
  return node && node.attrs && typeof node.attrs[name] === "string" ? node.attrs[name] : "";
}

function htmlText(root) {
  const parts = [];
  for (const node of htmlNodes(root, isTextNode)) {
    if (node.parent && (node.parent.tag === "script" || node.parent.tag === "style")) {
      continue;
    }
    parts.push(node.text);
  }
  return parts.join(" ").split(/\s+/).filter((part) => part !== "").join(" ");
}

function rankingJsonLd(body, board, page) {
  const pattern = /<script\b[^>]*type=["']application\/ld\+json["'][^>]*>([\s\S]*?)<\/script>/gi;
  let match;
  while ((match = pattern.exec(body)) !== null) {
    let value;
    try {
      value = JSON.parse(match[1]);
    } catch (error) {
      continue;
    }
    if (!isRecord(value) || value["@type"] !== "ItemList" || typeof value.url !== "string" || !Array.isArray(value.itemListElement)) {
      continue;
    }
    const rows = value.itemListElement;
    if (rows.some((row) => !isRecord(row) || integerField(row.position) === undefined || stringField(row.name) === undefined || stringField(row.url) === undefined)) {
      continue;
    }
    if (rankingUrlPage(value.url, board) !== page || rows.length === 0 || rows.length > 20) {
      continue;
    }
    return rows.map((row) => {
      const id = rankingDramaId(stringField(row.url));
      const title = stringField(row.name).trim();
      return { rank: integerField(row.position), drama: { id: host.dramaId(id), source: host.source, sourceId: id, title, name: title, channelName: "红果" } };
    });
  }
  return null;
}

function rankingArticle(article) {
  const label = htmlAttr(article, "aria-labelledby");
  const id = label.slice("rank-title-".length);
  if (!numericId(id)) {
    return null;
  }
  const headings = htmlNodes(article, (node) => (node.tag === "h2" || node.tag === "h3") && htmlAttr(node, "id") === label);
  if (headings.length !== 1 || !headings[0].parent || rankingDramaId(htmlAttr(headings[0].parent, "href")) !== id) {
    return null;
  }
  const title = htmlText(headings[0]);
  if (title === "" || runeCount(title) > 200) {
    return null;
  }
  const drama = { id: host.dramaId(id), source: host.source, sourceId: id, title, name: title, channelName: "红果" };
  let rank = 0;
  for (const link of htmlNodes(article, (node) => node.tag === "a" && htmlAttr(node, "aria-label").startsWith("查看"))) {
    if (rankingDramaId(htmlAttr(link, "href")) !== id) {
      return null;
    }
    const value = parseInteger(htmlText(link));
    if (value > 0 && (rank === 0 || rank === value)) {
      rank = value;
    }
    for (const image of htmlNodes(link, (node) => node.tag === "img")) {
      const cover = coverAddress(htmlAttr(image, "src"));
      if (cover !== "") {
        drama.cover = cover;
        drama.coverUrl = cover;
        break;
      }
    }
  }
  for (const node of htmlNodes(article, isTextNode)) {
    const text = node.text.trim();
    if (rankingMetricPattern.test(text)) {
      drama.heat = text;
    }
    if (text.startsWith("评分")) {
      drama.score = text.slice(2).trim();
    }
  }
  for (const paragraph of htmlNodes(article, (node) => node.tag === "p")) {
    const children = paragraph.children || [];
    const tags = [];
    for (const child of children) {
      if (child.tag === "span" && child.children && child.children.length === 1 && isTextNode(child.children[0])) {
        const value = htmlText(child);
        if (value !== "" && runeCount(value) <= 20 && !value.includes("热度")) {
          tags.push(value);
        }
      }
    }
    if (tags.length > 0) {
      drama.tags = tags;
      drama.categoryName = tags[0];
    } else if (children.length === 1 && isTextNode(children[0])) {
      drama.desc = htmlText(paragraph);
      drama.intro = drama.desc;
    }
  }
  return rank > 0 ? { rank, drama, metric: drama.heat || "" } : null;
}

function parseRankingDocument(body, board, page, loader) {
  if (body.length > 4 * 1024 * 1024) {
    throw rankingFormat();
  }
  let document;
  try {
    document = htmlTree(body);
  } catch (error) {
    throw rankingIncomplete();
  }
  let identified = !isEmptyRecord(loader);
  for (const node of htmlNodes(document, (item) => item.tag === "link" && htmlAttr(item, "rel") === "canonical")) {
    if (rankingUrlPage(htmlAttr(node, "href"), board) !== page) {
      throw rankingFormat();
    }
    identified = true;
  }
  if (!identified) {
    throw rankingIncomplete();
  }
  const pagination = htmlNodes(document, (node) => node.tag === "nav" && htmlAttr(node, "aria-label") === "榜单分页");
  if (pagination.length !== 1) {
    throw rankingIncomplete();
  }
  const current = htmlNodes(pagination[0], (node) => htmlAttr(node, "aria-current") === "page");
  if (current.length !== 1 || htmlText(current[0]) !== String(page)) {
    throw rankingFormat();
  }
  const result = { items: [], hasMore: false, totalPages: 0, updatedText: mapString(loader, "updatedText") };
  let maximumPage = page;
  for (const link of htmlNodes(pagination[0], (node) => node.tag === "a")) {
    const actual = rankingUrlPage(htmlAttr(link, "href"), board);
    if (actual === 0) {
      throw rankingFormat();
    }
    maximumPage = Math.max(maximumPage, actual);
    if (htmlAttr(link, "rel") === "next") {
      if (actual !== page + 1) {
        throw rankingFormat();
      }
      result.hasMore = true;
    }
  }
  if (!result.hasMore) {
    if (maximumPage !== page) {
      throw rankingFormat();
    }
    result.totalPages = page;
  }
  const linked = rankingJsonLd(body, board, page);
  if (linked !== null) {
    result.items = linked;
  } else {
    for (const list of htmlNodes(document, (node) => node.tag === "ol" && htmlAttr(node, "aria-label") !== "")) {
      const articles = htmlNodes(list, (node) => node.tag === "article" && htmlAttr(node, "aria-labelledby").startsWith("rank-title-"));
      if (articles.length === 0) {
        continue;
      }
      if (result.items.length !== 0 || articles.length > 20) {
        throw rankingFormat();
      }
      for (const article of articles) {
        const item = rankingArticle(article);
        if (item === null) {
          throw rankingIncomplete();
        }
        result.items.push(item);
      }
    }
  }
  if (result.items.length === 0) {
    throw rankingIncomplete();
  }
  const seen = new Set();
  let previous = (page - 1) * 20;
  for (const item of result.items) {
    if (!numericId(item.drama.sourceId) || item.drama.title === "" || item.rank <= previous || item.rank > page * 20 || seen.has(item.drama.sourceId)) {
      throw rankingFormat();
    }
    seen.add(item.drama.sourceId);
    previous = item.rank;
  }
  if (result.hasMore && result.items.length !== 20) {
    throw rankingIncomplete();
  }
  return result;
}

function rankingPage(boardId, page) {
  const board = rankingBoards[boardId];
  if (!board) {
    throw new Error("未知的红果榜单");
  }
  const deadline = Date.now() + rankingTimeoutMs;
  let lastError = null;
  for (let attempt = 0; attempt < 3; attempt++) {
    if (attempt > 0) {
      const wait = attempt * attempt * 300;
      if (remainingMs(deadline) <= wait) {
        throw lastError;
      }
      host.sleep(wait);
    }
    const address = siteBaseUrl + "/rank/" + board.path + (page > 1 ? "?page=" + page : "");
    const body = fetchSiteText(address, attempt > 0);
    try {
      return parseRanking(body, board, page);
    } catch (error) {
      if (!error.incomplete) {
        throw error;
      }
      lastError = error;
    }
  }
  throw lastError;
}

function parseSortDetail(body, id) {
  const row = nested(routerLoaderMap(parseRouterData(body), "detail_page", "detail_"), "seriesDetail");
  if (mapString(row, "series_id", "series_id_str") !== id || mapString(row, "series_name", "series_title") === "") {
    throw new Error("红果网页详情与请求剧集不符");
  }
  const patch = dramaFromRow(row, "") || {};
  patch.title = mapString(row, "series_name", "series_title");
  patch.name = patch.title;
  patch.onlineDate = timestampDate(mapString(row, "first_visible_time"));
  const cover = coverAddress(mapString(row, "series_cover", "cover"));
  if (cover !== "") {
    patch.cover = cover;
    patch.coverUrl = cover;
  }
  return patch;
}

function coverAddressFor(drama, id) {
  if (!numericId(id)) {
    throw new Error("无效的红果剧集 ID");
  }
  const result = appRequest("POST", paths.videoDetail, null, { series_id: id });
  const row = nested(result, "data", "video_data");
  if (mapString(row, "series_id_str", "series_id") !== id) {
    throw new Error("红果详情与请求剧集不符");
  }
  return coverAddress(mapString(row, "series_cover", "cover"));
}

function needsExtraMetadata(drama) {
  if (String(drama.sourceId || "").startsWith(bookPrefix)) {
    return false;
  }
  return !drama.onlineDate || !drama.score;
}

function extraMetadata(drama, id) {
  if (!numericId(id)) {
    throw new Error("红果剧集 ID 无效");
  }
  let patch = null;
  if (!drama.onlineDate) {
    const raw = parseSortDetail(fetchSiteText(siteBaseUrl + "/detail?series_id=" + queryEscape(id)), id);
    if (raw.id === drama.id) {
      patch = raw;
    }
  }
  if (!drama.score && !(patch !== null && nativeScore(patch.score) !== "")) {
    const score = searchScore(drama.id, drama.title);
    if (score !== "") {
      patch = patch || { id: drama.id };
      patch.score = score;
    }
  }
  return patch;
}

function catalogState() {
  return currentState();
}

function restoredCursor(raw) {
  if (!isRecord(raw)) {
    return null;
  }
  const cursor = emptyCursor();
  for (const key of ["sessionId", "lastId", "pageSignature", "updatedAt"]) {
    if (raw[key] !== undefined && raw[key] !== null) {
      if (typeof raw[key] !== "string") {
        return null;
      }
      cursor[key] = raw[key];
    }
  }
  for (const key of ["initialized", "exhausted"]) {
    if (raw[key] !== undefined && raw[key] !== null) {
      if (typeof raw[key] !== "boolean") {
        return null;
      }
      cursor[key] = raw[key];
    }
  }
  if (raw.offset !== undefined && raw.offset !== null) {
    if (!Number.isInteger(raw.offset)) {
      return null;
    }
    cursor.offset = raw.offset;
  }
  return cursor;
}

function restoreCatalogState(raw) {
  if (!isRecord(raw) || raw.version !== 1 || !numericId(raw.deviceId) || !numericId(raw.installId)) {
    return null;
  }
  const state = {
    version: 1, deviceId: raw.deviceId, installId: raw.installId, registered: raw.registered === true,
    helperDeviceId: typeof raw.helperDeviceId === "string" ? raw.helperDeviceId : "",
    helperInstallId: typeof raw.helperInstallId === "string" ? raw.helperInstallId : "",
    helperRegistered: raw.helperRegistered === true, feeds: {},
  };
  if (!numericId(state.helperDeviceId) || !numericId(state.helperInstallId)) {
    state.helperDeviceId = newDeviceId();
    state.helperInstallId = newDeviceId();
    state.helperRegistered = false;
  }
  for (const name of Object.keys(isRecord(raw.feeds) ? raw.feeds : {})) {
    const known = genres.some((genre) => name === genre.key || name === "category:" + genre.key);
    const cursor = restoredCursor(raw.feeds[name]);
    if (!known || cursor === null || !cursor.initialized || cursor.offset < 0 || cursor.offset > 1000000 || cursor.sessionId.length > 4096 ||
      cursor.lastId.length > 256 || cursor.pageSignature.length > 64) {
      continue;
    }
    state.feeds[name] = cursor;
  }
  host.exclusive(() => {
    const current = readState();
    if (current === null || Object.keys(current.feeds || {}).length === 0) {
      writeState(state);
    }
  });
  return null;
}

function audioTab(category) {
  const found = audioCategories.find((item) => item.key === category);
  return found ? found.tab : audioCategories[0].tab;
}

function audioBooks(value) {
  const books = [];
  const walk = (node, depth) => {
    if (depth > 8) {
      return;
    }
    if (Array.isArray(node)) {
      node.forEach((item) => walk(item, depth + 1));
    } else if (isRecord(node)) {
      if (Array.isArray(node.book_data)) {
        books.push(...node.book_data.filter(isRecord));
      }
      for (const key of Object.keys(node)) {
        if (key !== "book_data" && (Array.isArray(node[key]) || isRecord(node[key]))) {
          walk(node[key], depth + 1);
        }
      }
    }
  };
  walk(value, 0);
  return books;
}

function audioDrama(book, category) {
  const bookId = mapString(book, "book_id", "bookId");
  if (!numericId(bookId)) {
    return null;
  }
  const sourceId = bookPrefix + bookId;
  const title = mapString(book, "book_name", "bookName", "original_book_name") || bookId;
  const cover = firstNonEmpty(mapString(book, "audio_thumb_url_hd", "audio_thumb_url"), mapString(book, "thumb_url", "horiz_thumb_url"));
  const intro = mapString(book, "abstract", "book_abstract");
  const genre = mapString(book, "category", "genre_name");
  const count = mapString(book, "chapter_number", "serial_count", "chapterNumber");
  const tags = [];
  const kind = mapString(book, "genre");
  if (kind === "4") {
    tags.push("真人录音");
  } else if (kind === "0" || kind === "6") {
    tags.push("AI 朗读");
  }
  tags.push(...mapStringList(book, "tags"));
  return {
    id: host.dramaId(sourceId), source: host.source, sourceId, title, name: title, desc: intro, intro,
    cover, coverUrl: cover, categoryName: firstNonEmpty(genre, category), channelName: "红果听书",
    remark: count !== "" ? "共" + count + "章" : "", totalEpisode: count, episodeCount: count, tags,
  };
}

function audioFeed(tab, first) {
  const extra = { tab_type: tab, offset: "0", client_req_type: first ? "1" : "2" };
  const result = appRequest("GET", paths.bookmallTab, extra, null);
  for (const item of anyList(nested(result, "data").tab_item)) {
    if (mapString(item, "tab_type") === tab) {
      return audioBooks(item);
    }
  }
  throw new Error("红果听书频道数据格式异常");
}

function audioCatalogPage(page, category) {
  page = Math.max(page, 1);
  const attempts = page > 1 ? 3 : 1;
  const items = [];
  const seen = new Set();
  for (let attempt = 0; attempt < attempts && items.length === 0; attempt++) {
    for (const book of audioFeed(audioTab(category), page === 1)) {
      const drama = audioDrama(book, "听书");
      if (drama === null || seen.has(drama.id) || (page > 1 && host.isKnown(drama.id))) {
        continue;
      }
      seen.add(drama.id);
      items.push(drama);
    }
  }
  return { items, hasMore: items.length > 0 && page < 200 };
}

function searchAudio(page, query, deadline) {
  const offset = String((page - 1) * audioSearchSize);
  const extra = { query, offset, count: String(audioSearchSize), tab_type: audioSearchTab };
  if (page > 1) {
    extra.passback = offset;
    const searchId = host.cacheGet("audioSearchId:" + query);
    if (searchId !== null) {
      extra.search_id = searchId;
    }
  }
  const result = appRequest("GET", paths.audioSearch, extra, null, { deadline });
  let tab = null;
  for (const item of anyList(result.search_tabs)) {
    if (mapString(item, "tab_type") === audioSearchTab) {
      tab = item;
    }
  }
  if (tab === null) {
    throw new Error("红果听书搜索未返回有效结果");
  }
  const searchId = mapString(tab, "search_id");
  if (page === 1 && searchId !== "") {
    host.cacheSet("audioSearchId:" + query, searchId, 30 * minuteMs);
  }
  const items = [];
  const seen = new Set();
  for (const cell of anyList(tab.data)) {
    for (const book of anyList(isRecord(cell) ? cell.book_data : null)) {
      const drama = audioDrama(book, "听书");
      if (drama !== null && !seen.has(drama.sourceId)) {
        seen.add(drama.sourceId);
        items.push(drama);
      }
    }
  }
  return { items, hasMore: tab.has_more === true };
}

function audioTone(bookId) {
  const result = appRequest("GET", paths.audioTone, { book_id: bookId }, null);
  for (const item of anyList(nested(result, "data").tts_tones)) {
    const id = parseInteger(mapString(item, "id", "tone_id"));
    if (id > 0) {
      return id;
    }
  }
  return 0;
}

function audioEntry(bookId) {
  if (!numericId(bookId)) {
    throw new Error("红果听书 ID 无效");
  }
  const cached = cacheRead("book:" + bookId);
  if (cached !== null) {
    return cached;
  }
  const result = appRequest("GET", paths.audioDetail, { book_id: bookId }, null);
  const detailData = nested(result, "data");
  if (mapString(detailData, "book_id") !== bookId) {
    throw new Error("红果听书未返回所请求的书籍");
  }
  const drama = audioDrama(detailData, "听书");
  if (drama === null) {
    throw new Error("红果听书详情无效");
  }
  const directory = appRequest("GET", paths.audioDirectory, { book_id: bookId }, null);
  let items = anyList(nested(directory, "data").item_data_list);
  if (items.length === 0) {
    items = anyList(nested(directory, "data").item_list);
  }
  const chapters = [];
  items.forEach((item, index) => {
    const itemId = mapString(item, "item_id", "chapter_id");
    if (!numericId(itemId)) {
      return;
    }
    chapters.push({
      id: host.chapterId(drama.sourceId, itemId), source: host.source, title: mapString(item, "title") || "第" + (index + 1) + "章",
      videoUrl: audioScheme + itemId, currentEpisode: index + 1,
    });
  });
  if (chapters.length === 0) {
    throw new Error("红果听书未返回章节");
  }
  if (drama.totalEpisode === "") {
    drama.totalEpisode = chapters.length;
    drama.episodeCount = chapters.length;
  }
  let tone = 0;
  try {
    tone = audioTone(bookId);
  } catch (error) {}
  const entry = { drama, chapters, tone };
  cacheWrite("book:" + bookId, entry, 5 * minuteMs);
  return entry;
}

function audioDetail(bookId) {
  const entry = audioEntry(bookId);
  return { drama: entry.drama, chapters: entry.chapters };
}

function resolveAudioMedia(task) {
  const [source, sourceId] = splitDramaId(task.dramaId);
  const bookId = sourceId.startsWith(bookPrefix) ? sourceId.slice(bookPrefix.length) : "";
  if (source !== host.source || !numericId(bookId)) {
    throw new Error("红果听书任务无效");
  }
  const chapterId = task.chapter.videoUrl.slice(audioScheme.length);
  if (!numericId(chapterId)) {
    throw new Error("红果听书章节无效");
  }
  const cached = cacheRead("book:" + bookId);
  let tone = cached !== null ? cached.tone : 0;
  if (cached === null) {
    try {
      tone = audioTone(bookId);
    } catch (error) {}
  }
  const extra = { book_id: bookId, item_ids: chapterId, req_type: "0" };
  if (tone > 0) {
    extra.tone_id = String(tone);
  }
  const result = appRequest("GET", paths.audioPlayInfo, extra, null);
  for (const item of anyList(result.data)) {
    const address = mapString(item, "main_url", "backup_url");
    if (address === "") {
      continue;
    }
    const seconds = parseNumber(mapString(item, "duration"));
    const media = { url: address, referer: mediaReferer, durationMs: seconds > 0 ? Math.trunc(seconds * secondMs) : 0 };
    const keyText = mapString(item, "encryption_key");
    if (keyText !== "" || mapString(item, "is_encrypt") === "true") {
      media.cencKey = contentKey(keyText);
    }
    return media;
  }
  throw new Error("红果听书未返回播放地址");
}

module.exports = {
  playbackQuery,
  signPlaybackV5,
  contentKey,
  categories,
  validCategory,
  catalogPage,
  search,
  detail,
  resolveMedia,
  suggestions,
  validRecommendation,
  recommendations,
  danmakuIds,
  danmaku,
  devices,
  rankingPage,
  seasons,
  coverAddress: coverAddressFor,
  needsExtraMetadata,
  extraMetadata,
  catalogState,
  restoreCatalogState,
};

      return {
        playbackQuery: playbackQuery,
        signPlaybackV5: signPlaybackV5,
        contentKey: contentKey
      };
    })(v5Host);

    function decodeBase64UrlMaybe(raw) {
      var s = String(raw || '').trim();
      if (!s) return '';
      if (/^https?:\/\//i.test(s)) return s;
      try {
        var dec = utf8Decode(v5Host.base64Decode(s)).trim();
        return /^https?:\/\//i.test(dec) ? dec : '';
      } catch (_) {
        return '';
      }
    }

    var _legacyParsePlayResponse = HongguoRuleEngine.parsePlayResponse.bind(HongguoRuleEngine);

    HongguoRuleEngine.version = '2026.11.19.1';

    HongguoRuleEngine.buildPlayRequest = function(seriesId, vid, episodeNum, identity) {
      if (typeof identity === 'string') {
        try { identity = JSON.parse(identity); } catch (_) { identity = {}; }
      }
      identity = identity || {};
      var deviceId = String(identity.device_id || identity.deviceId || '7435190845678901234');
      var installId = String(identity.iid || identity.install_id || identity.installId || '7435190845678905678');
      var rawVid = String(vid || seriesId || '').trim();
      var vidList = rawVid.split(',').map(function(x) { return x.trim(); }).filter(Boolean);
      if (vidList.length === 0 && rawVid) vidList = [rawVid];

      var bodyStr = JSON.stringify({
        biz_param: {
          detail_page_version: 0,
          device_level: 3,
          disable_digg_stat: false,
          disable_video_relate_book: false,
          need_all_video_definition: true,
          need_mp4_align: false,
          use_os_player: false,
          use_server_dns: false,
          video_platform: 1024
        },
        mixed_video_id_map: { '1004': vidList },
        dr_scene: 'player'
      });

      var values = __v5.playbackQuery(deviceId, installId);
      // 7.4.3.32 对部分新剧只返回 bytevc2 (H.266)，备用通道自动降级 version_code=58032 获取 bytevc1/h264 明文流与 CENC 密钥
      var legacyValues = Object.assign({}, values, {
        version_code: '58032',
        update_version_code: '58032',
        version_name: '5.8.0.32'
      });
      var bodyBytes = utf8Encode(bodyStr);
      var nowMs = Date.now();
      var primary = __v5.signPlaybackV5(V5_PRIMARY_URL, values, bodyBytes, nowMs);
      var backup = __v5.signPlaybackV5(V5_BACKUP_URL, legacyValues, bodyBytes, nowMs);

      var primaryHeaders = Object.assign({ 'User-Agent': V5_UA, 'Accept': 'application/json' }, primary.headers || {});
      var backupHeaders = Object.assign({ 'User-Agent': V5_UA, 'Accept': 'application/json' }, backup.headers || {});

      return JSON.stringify({
        url: primary.url,
        method: 'POST',
        headers: primaryHeaders,
        body: bodyStr,
        backup_url: backup.url,
        backup_method: 'POST',
        backup_headers: backupHeaders,
        backup_body: bodyStr,
        web_url: 'https://hongguoduanju.com/player/' + encodeURIComponent(String(seriesId || '_')) + '/' + encodeURIComponent(vidList[0] || rawVid)
      });
    };

    HongguoRuleEngine.parsePlayResponse = function(responseInput, seriesId, vid, episodeNum, supportsHevc) {
      if (supportsHevc === undefined) supportsHevc = true;
      var json;
      try {
        json = typeof responseInput === 'string' ? JSON.parse(responseInput) : responseInput;
      } catch (e) {
        return JSON.stringify({ code: -1, error: 'JSON parse error: ' + e.message });
      }
      var targetVid = String(vid || seriesId || '').trim();
      var d = json && json.data;
      var b1004 = d && d['1004'];
      var bucket = (b1004 && typeof b1004 === 'object' && Object.keys(b1004).length > 0) ? b1004 : (d || {});
      var entry = bucket && bucket[targetVid];
      if (!entry && bucket && typeof bucket === 'object') {
        var firstK = Object.keys(bucket).find(function(k) { return bucket[k] && bucket[k].video_model; });
        if (firstK) entry = bucket[firstK];
      }
      if (!entry || !entry.video_model) {
        return _legacyParsePlayResponse(responseInput, seriesId, vid, episodeNum, supportsHevc);
      }

      var model = entry.video_model;
      if (typeof model === 'string' && model) {
        var trimmed = model.trim();
        if (trimmed.charAt(0) === '{') {
          model = JSON.parse(trimmed);
        } else {
          var decStr = utf8Decode(v5Host.base64Decode(trimmed));
          model = JSON.parse(decStr);
        }
      }
      var rawList = Array.isArray(model && model.video_list)
        ? model.video_list
        : Object.values((model && model.video_list) || {});

      var streams = {};
      var backupStreams = {};
      var contentKeyHex = null;
      var kid = null;
      var bestHeight = -1;
      var defaultQuality = '1080P';

      for (var i = 0; i < rawList.length; i++) {
        var v = rawList[i];
        if (!v) continue;
        var rawCodec = String((v.video_meta && v.video_meta.codec_type) || v.codec_type || '').toLowerCase();
        if (rawCodec === 'bytevc2') continue;
        var isHevc = (rawCodec === 'bytevc1' || rawCodec === 'hevc' || rawCodec === 'h265');
        if (isHevc && !supportsHevc) continue;

        var mainUrl = decodeBase64UrlMaybe(v.main_url);
        if (!mainUrl) continue;
        var backupUrl = decodeBase64UrlMaybe(v.backup_url_1 || v.backup_url);
        var spade = String((v.encrypt_info && v.encrypt_info.spade_a) || v.spade_a || '').trim();
        var rawKid = String((v.encrypt_info && v.encrypt_info.kid) || v.kid || '').trim();
        var vKid = /^[0-9a-fA-F]{32}$/.test(rawKid) ? rawKid.toLowerCase() : null;
        var vKeyHex = null;
        if (spade) {
          try {
            var keyOut = __v5.contentKey(spade);
            var keyStr = String(keyOut || '').trim();
            if (/^[0-9a-fA-F]{32}$/.test(keyStr)) {
              vKeyHex = keyStr.toLowerCase();
            } else if (keyStr) {
              var kb = v5Host.base64Decode(keyStr);
              if (kb && kb.length === 16) vKeyHex = v5Host.hexEncode(kb).toLowerCase();
            }
          } catch (_) {
            continue;
          }
        }
        var defStr = String((v.video_meta && v.video_meta.definition) || v.definition || '').toLowerCase();
        var defMatch = defStr.match(/(\d{3,4})p/);
        var h = Number((v.video_meta && v.video_meta.vheight) || v.vheight || (defMatch ? defMatch[1] : 0) || 0);
        var tier = h >= 1000 ? '1080P' : (h >= 700 ? '720P' : (h >= 500 ? '540P' : '360P'));
        if (!streams[tier]) streams[tier] = mainUrl;
        if (backupUrl) {
          if (!backupStreams[tier]) backupStreams[tier] = [];
          if (backupStreams[tier].indexOf(backupUrl) === -1) backupStreams[tier].push(backupUrl);
        }
        if (h >= bestHeight) {
          bestHeight = h;
          defaultQuality = tier;
          if (vKeyHex) contentKeyHex = vKeyHex;
          if (vKid) kid = vKid;
        }
      }

      if (Object.keys(streams).length === 0) {
        return JSON.stringify({ code: -1, error: 'No compatible V5 streams extracted' });
      }
      if (!streams['1080P']) streams['1080P'] = streams[defaultQuality];

      return JSON.stringify({
        code: 0,
        series_id: String(seriesId || ''),
        vid: targetVid,
        episode: Number(episodeNum || 1),
        default_quality: defaultQuality,
        streams: streams,
        backup_streams: Object.keys(backupStreams).length > 0 ? backupStreams : null,
        encrypted_streams: null,
        key_seed: null,
        content_key_hex: contentKeyHex,
        kid: kid,
        ttl_seconds: 1200,
        fallback_api: null,
        version: '2026.11.19.1',
        error: null
      });
    };

    HongguoRuleEngine.buildAudioPlayRequest = function(bookId, itemId, toneId, identity) {
      if (typeof identity === 'string') {
        try { identity = JSON.parse(identity); } catch (_) { identity = {}; }
      }
      identity = identity || {};
      var deviceId = String(identity.device_id || identity.deviceId || '7435190845678901234');
      var installId = String(identity.iid || identity.install_id || identity.installId || '7435190845678905678');
      var cleanBookId = String(bookId || '').replace(/^book-/, '').trim();
      var cleanItemId = String(itemId || '').replace(/^ep-/, '').trim();
      var values = Object.assign({}, __v5.playbackQuery(deviceId, installId), {
        book_id: cleanBookId,
        item_ids: cleanItemId,
        req_type: '0'
      });
      if (Number(toneId) > 0) values.tone_id = String(Number(toneId));
      var nowMs = Date.now();
      var primary = __v5.signPlaybackV5('https://api5-normal-sinfonlineb.fqnovel.com/reading/reader/audio/playinfo/', values, null, nowMs);
      var backup = __v5.signPlaybackV5('https://api5-normal-sinfonlinea.fqnovel.com/reading/reader/audio/playinfo/', values, null, nowMs);
      return JSON.stringify({
        url: primary.url,
        method: 'GET',
        headers: Object.assign({ 'User-Agent': V5_UA, 'Accept': 'application/json' }, primary.headers || {}),
        backup_url: backup.url,
        backup_method: 'GET',
        backup_headers: Object.assign({ 'User-Agent': V5_UA, 'Accept': 'application/json' }, backup.headers || {})
      });
    };

    HongguoRuleEngine.parseAudioPlayResponse = function(responseInput, bookId, itemId) {
      var json;
      try {
        json = typeof responseInput === 'string' ? JSON.parse(responseInput) : responseInput;
      } catch (e) {
        return JSON.stringify({ code: -1, error: 'JSON parse error: ' + e.message });
      }
      var list = Array.isArray(json && json.data) ? json.data : [];
      for (var i = 0; i < list.length; i++) {
        var item = list[i];
        var mainUrl = String((item && (item.main_url || item.backup_url)) || '').trim();
        if (!/^https?:\/\//i.test(mainUrl)) continue;
        var backupUrl = String((item && item.backup_url) || '').trim();
        var keyHex = null;
        if (item && item.encryption_key) {
          try {
            var keyOut = __v5.contentKey(String(item.encryption_key).trim());
            var keyStr = String(keyOut || '').trim();
            if (/^[0-9a-fA-F]{32}$/.test(keyStr)) {
              keyHex = keyStr.toLowerCase();
            } else if (keyStr) {
              var kb = v5Host.base64Decode(keyStr);
              if (kb && kb.length === 16) keyHex = v5Host.hexEncode(kb).toLowerCase();
            }
          } catch (_) {}
        }
        return JSON.stringify({
          code: 0,
          book_id: String(bookId || ''),
          item_id: String(itemId || ''),
          play_url: mainUrl,
          backup_url: (/^https?:\/\//i.test(backupUrl) && backupUrl !== mainUrl) ? backupUrl : null,
          content_key_hex: keyHex,
          ttl_seconds: 1200,
          version: '2026.11.17.3'
        });
      }
      return JSON.stringify({ code: -1, error: 'No audio stream in playinfo response' });
    };
  })();

  global.HongguoRuleEngine = HongguoRuleEngine;

  if (typeof module !== 'undefined' && module.exports) {
    module.exports = {
      HongguoRuleEngine,
      deriveContentKey,
      signPlaybackRequest,
      branchOf,
      buildMedusa,
      sm3,
      xGorgon,
      helios,
      VERSION: ENGINE_VERSION
    };
  }
})(typeof globalThis !== 'undefined' ? globalThis : typeof window !== 'undefined' ? window : this);
