/**
 * FlashMusic Dynamic Playback Rule Engine (方案 A 客户端分布式直拉完整内核)
 * Version: 2026.11.11.7
 * License: Proprietary / FlashMusic Project
 *
 * 全链路去中心化实现：
 * 1. 纯 JS Buffer / MD5 / SM3 / SHA-512 / AES-128-CBC / Simon64-Argus / ARX-Ladon 密码学基元（0 Node 依赖）
 * 2. 匿名设备端侧注册加密封包与凭证解析 (device_register)
 * 3. 红果全套请求签名：x-argus(551) / x-ladon / x-gorgon / x-helios / x-medusa / branchOf===0
 * 4. 视频地址 AES-CBC 解密 (decryptSpadeUrl) + content_key_hex 推导
 */
(function(global) {
  const ENGINE_VERSION = '2026.11.11.7';

  // --- 1. 跨平台 Buffer Polyfill (兼容 WebView2 / 浏览器 / QuickJS / Node) ---
  const B = (function() {
    if (typeof global.Buffer !== 'undefined' && typeof global.Buffer.alloc === 'function' && typeof global.Buffer.from === 'function') {
      return global.Buffer;
    }
    function BufferShim(arg) {
      if (typeof arg === 'number') {
        const u = new Uint8Array(arg);
        Object.setPrototypeOf(u, BufferShim.prototype);
        return u;
      }
      if (Array.isArray(arg) || arg instanceof Uint8Array || arg instanceof ArrayBuffer) {
        const u = arg instanceof ArrayBuffer ? new Uint8Array(arg) : new Uint8Array(arg);
        Object.setPrototypeOf(u, BufferShim.prototype);
        return u;
      }
      if (typeof arg === 'string') {
        const enc = arguments[1] || 'utf8';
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
          const norm = arg.replace(/-/g, '+').replace(/_/g, '/');
          const bin = typeof atob !== 'undefined' ? atob(norm) : '';
          const u = new Uint8Array(bin.length);
          for (let i = 0; i < bin.length; i++) u[i] = bin.charCodeAt(i) & 255;
          Object.setPrototypeOf(u, BufferShim.prototype);
          return u;
        }
        const u = new TextEncoder().encode(arg);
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
        let bin = '';
        const chunk = 0x8000;
        for (let i = 0; i < this.length; i += chunk) {
          bin += String.fromCharCode.apply(null, this.subarray(i, Math.min(i + chunk, this.length)));
        }
        return typeof btoa !== 'undefined' ? btoa(bin) : bin;
      }
      return new TextDecoder().decode(this);
    };
    BufferShim.prototype.subarray = function(start, end) {
      const sub = Uint8Array.prototype.subarray.call(this, start, end);
      Object.setPrototypeOf(sub, BufferShim.prototype);
      return sub;
    };
    BufferShim.prototype.reverse = function() {
      Uint8Array.prototype.reverse.call(this);
      return this;
    };
    global.Buffer = BufferShim;
    return BufferShim;
  })();

  function getRandomBytes(n) {
    const u = B.alloc(n);
    if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
      crypto.getRandomValues(u);
    } else {
      for (let i = 0; i < n; i++) u[i] = Math.floor(Math.random() * 256);
    }
    return u;
  }

  function randomUUID() {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
      return crypto.randomUUID();
    }
    const b = getRandomBytes(16);
    b[6] = (b[6] & 0x0f) | 0x40;
    b[8] = (b[8] & 0x3f) | 0x80;
    const h = B.from(b).toString('hex');
    return `${h.slice(0,8)}-${h.slice(8,12)}-${h.slice(12,16)}-${h.slice(16,20)}-${h.slice(20)}`;
  }

  // --- 2. 纯 JS MD5 ---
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
    const buf = typeof input === 'string' ? B.from(input, 'utf8') : B.from(input);
    const bin = [];
    for (let i = 0; i < buf.length * 8; i += 8) bin[i >> 5] |= (buf[i / 8] & 255) << (i % 32);
    const words = binlMD5(bin, buf.length * 8);
    let hex = '';
    for (let i = 0; i < 16; i++) hex += ((words[i >> 2] >> ((i % 4) * 8)) & 255).toString(16).padStart(2, '0');
    return hex;
  }

  function md5DigestBuffer(input) { return B.from(pureJsMd5(input), 'hex'); }
  function md5Upper(input) { return pureJsMd5(input).toUpperCase(); }

  // --- 3. 纯 JS SHA-512 (64位 BigInt 散列，同步执行) ---
  const SHA512_K = [
    0x428a2f98d728ae22n, 0x7137449123ef65cdn, 0xb5c0fbcfec4d3b2fn, 0xe9b5dba58189dbbcn,
    0x3956c25bf348b538n, 0x59f111f1b605d019n, 0x923f82a4af194f9bn, 0xab1c5ed5da6d8118n,
    0xd807aa98a3030242n, 0x12835b0145706fben, 0x243185be4ee4b28cn, 0x550c7dc3d5ffb4e2n,
    0x72be5d74f27b896fn, 0x80deb1fe3b1696b1n, 0x9bdc06a725c71235n, 0xc19bf174cf692694n,
    0xe49b69c19ef14ad2n, 0xefbe4786384f25e3n, 0x0fc19dc68b8cd5b5n, 0x240ca1cc77ac9c65n,
    0x2de92c6f592b0275n, 0x4a7484aa6ea6e483n, 0x5cb0a9dcbd41fbd4n, 0x76f988da831153b5n,
    0x983e5152ee66dfabn, 0xa831c66d2db43210n, 0xb00327c898fb213fn, 0xbf597fc7beef0ee4n,
    0xc6e00bf33da88fc2n, 0xd5a79147930aa725n, 0x06ca6351e003826fn, 0x142929670a0e6e70n,
    0x27b70a8546d22ffcn, 0x2e1b21385c26c926n, 0x4d2c6dfc5ac42aedn, 0x53380d139d95b3dfn,
    0x650a73548baf63den, 0x766a0abb3c77b2a8n, 0x81c2c92e47edaee6n, 0x92722c851482353bn,
    0xa2bfe8a14cf10364n, 0xa81a664bbc423001n, 0xc24b8b70d0f89791n, 0xc76c51a30654be30n,
    0xd192e819d6ef5218n, 0xd69906245565a910n, 0xf40e35855771202an, 0x106aa07032bbd1b8n,
    0x19a4c116b8d2d0c8n, 0x1e376c085141ab53n, 0x2748774cdf8eeb99n, 0x34b0bcb5e19b48a8n,
    0x391c0cb3c5c95a63n, 0x4ed8aa4ae3418acbn, 0x5b9cca4f7763e373n, 0x682e6ff3d6b2b8a3n,
    0x748f82ee5defb2fcn, 0x78a5636f43172f60n, 0x84c87814a1f0ab72n, 0x8cc702081a6439ecn,
    0x90befffa23631e28n, 0xa4506cebde82bde9n, 0xbef9a3f7b2c67915n, 0xc67178f2e372532bn,
    0xca273eceea26619cn, 0xd186b8c721c0c207n, 0xeada7dd6cde0eb1en, 0xf57d4f7fee6ed178n,
    0x06f067aa72176fban, 0x0a637dc5a2c898a6n, 0x113f9804bef90daen, 0x1b710b35131c471bn,
    0x28db77f523047d84n, 0x32caab7b40c72493n, 0x3c9ebe0a15c9bebcn, 0x431d67c49c100d4cn,
    0x4cc5d4becb3e42b6n, 0x597f299cfc657e2an, 0x5fcb6fab3ad6faecn, 0x6c44198c4a475817n
  ];
  const MASK64 = 0xffffffffffffffffn;
  function ror64b(x, n) { return ((x >> n) | (x << (64n - n))) & MASK64; }
  function sha512(input) {
    const src = B.isBuffer(input) ? input : B.from(input);
    const bitLen = BigInt(src.length) * 8n;
    const padLen = ((src.length + 17 + 127) & ~127);
    const padded = B.alloc(padLen);
    src.copy(padded);
    padded[src.length] = 0x80;
    const dv = new DataView(padded.buffer, padded.byteOffset, padded.byteLength);
    dv.setBigUint64(padLen - 8, bitLen, false);

    let H = [
      0x6a09e667f3bcc908n, 0xbb67ae8584caa73bn, 0x3c6ef372fe94f82bn, 0xa54ff53a5f1d36f1n,
      0x510e527fade682d1n, 0x9b05688c2b3e6c1fn, 0x1f83d9abfb41bd6bn, 0x5be0cd19137e2179n
    ];
    const w = new Array(80);
    for (let off = 0; off < padLen; off += 128) {
      for (let i = 0; i < 16; i++) w[i] = dv.getBigUint64(off + i * 8, false);
      for (let i = 16; i < 80; i++) {
        const s0 = ror64b(w[i - 15], 1n) ^ ror64b(w[i - 15], 8n) ^ (w[i - 15] >> 7n);
        const s1 = ror64b(w[i - 2], 19n) ^ ror64b(w[i - 2], 61n) ^ (w[i - 2] >> 6n);
        w[i] = (w[i - 16] + s0 + w[i - 7] + s1) & MASK64;
      }
      let [a, b, c, d, e, f, g, h] = H;
      for (let i = 0; i < 80; i++) {
        const S1 = ror64b(e, 14n) ^ ror64b(e, 18n) ^ ror64b(e, 41n);
        const ch = (e & f) ^ ((~e) & g);
        const temp1 = (h + S1 + ch + SHA512_K[i] + w[i]) & MASK64;
        const S0 = ror64b(a, 28n) ^ ror64b(a, 34n) ^ ror64b(a, 39n);
        const maj = (a & b) ^ (a & c) ^ (b & c);
        const temp2 = (S0 + maj) & MASK64;
        h = g; g = f; f = e; e = (d + temp1) & MASK64;
        d = c; c = b; b = a; a = (temp1 + temp2) & MASK64;
      }
      H[0] = (H[0] + a) & MASK64; H[1] = (H[1] + b) & MASK64;
      H[2] = (H[2] + c) & MASK64; H[3] = (H[3] + d) & MASK64;
      H[4] = (H[4] + e) & MASK64; H[5] = (H[5] + f) & MASK64;
      H[6] = (H[6] + g) & MASK64; H[7] = (H[7] + h) & MASK64;
    }
    const out = B.alloc(64);
    const od = new DataView(out.buffer, out.byteOffset, out.byteLength);
    for (let i = 0; i < 8; i++) od.setBigUint64(i * 8, H[i], false);
    return out;
  }

  // --- 4. 纯 JS AES-128-CBC (同步，用于 ttEncrypt & decryptSpadeUrl) ---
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
  const AES_INV_SBOX = new Uint8Array(256);
  for (let i = 0; i < 256; i++) AES_INV_SBOX[AES_SBOX[i]] = i;
  const RCON = [0x01,0x02,0x04,0x08,0x10,0x20,0x40,0x80,0x1b,0x36];
  function xtime(a) { return ((a << 1) ^ ((a & 0x80) ? 0x1b : 0)) & 0xff; }
  function gmul(a, b) {
    let p = 0;
    for (let i = 0; i < 8; i++) {
      if (b & 1) p ^= a;
      a = xtime(a);
      b >>= 1;
    }
    return p;
  }
  function aesKeyExpand128(key) {
    const w = new Uint8Array(176);
    w.set(key.subarray(0, 16));
    let bytes = 16, rconIdx = 0;
    while (bytes < 176) {
      let t0 = w[bytes - 4], t1 = w[bytes - 3], t2 = w[bytes - 2], t3 = w[bytes - 1];
      if (bytes % 16 === 0) {
        const tmp = t0;
        t0 = AES_SBOX[t1] ^ RCON[rconIdx++];
        t1 = AES_SBOX[t2];
        t2 = AES_SBOX[t3];
        t3 = AES_SBOX[tmp];
      }
      w[bytes] = w[bytes - 16] ^ t0; bytes++;
      w[bytes] = w[bytes - 16] ^ t1; bytes++;
      w[bytes] = w[bytes - 16] ^ t2; bytes++;
      w[bytes] = w[bytes - 16] ^ t3; bytes++;
    }
    return w;
  }
  function aesEncBlock(inp, off, out, ooff, w) {
    const s = new Uint8Array(16);
    for (let i = 0; i < 16; i++) s[i] = inp[off + i] ^ w[i];
    for (let r = 1; r <= 10; r++) {
      for (let i = 0; i < 16; i++) s[i] = AES_SBOX[s[i]];
      let t = s[1]; s[1] = s[5]; s[5] = s[9]; s[9] = s[13]; s[13] = t;
      t = s[2]; s[2] = s[10]; s[10] = t; t = s[6]; s[6] = s[14]; s[14] = t;
      t = s[15]; s[15] = s[11]; s[11] = s[7]; s[7] = s[3]; s[3] = t;
      if (r < 10) {
        for (let c = 0; c < 4; c++) {
          const i = c * 4;
          const a0 = s[i], a1 = s[i+1], a2 = s[i+2], a3 = s[i+3];
          s[i]   = xtime(a0) ^ xtime(a1) ^ a1 ^ a2 ^ a3;
          s[i+1] = a0 ^ xtime(a1) ^ xtime(a2) ^ a2 ^ a3;
          s[i+2] = a0 ^ a1 ^ xtime(a2) ^ xtime(a3) ^ a3;
          s[i+3] = xtime(a0) ^ a0 ^ a1 ^ a2 ^ xtime(a3);
        }
      }
      const ro = r * 16;
      for (let i = 0; i < 16; i++) s[i] ^= w[ro + i];
    }
    out.set(s, ooff);
  }
  function aesDecBlock(inp, off, out, ooff, w) {
    const s = new Uint8Array(16);
    for (let i = 0; i < 16; i++) s[i] = inp[off + i] ^ w[160 + i];
    for (let r = 9; r >= 0; r--) {
      let t = s[13]; s[13] = s[9]; s[9] = s[5]; s[5] = s[1]; s[1] = t;
      t = s[2]; s[2] = s[10]; s[10] = t; t = s[6]; s[6] = s[14]; s[14] = t;
      t = s[3]; s[3] = s[7]; s[7] = s[11]; s[11] = s[15]; s[15] = t;
      for (let i = 0; i < 16; i++) s[i] = AES_INV_SBOX[s[i]];
      const ro = r * 16;
      for (let i = 0; i < 16; i++) s[i] ^= w[ro + i];
      if (r > 0) {
        for (let c = 0; c < 4; c++) {
          const i = c * 4;
          const a0 = s[i], a1 = s[i+1], a2 = s[i+2], a3 = s[i+3];
          s[i]   = gmul(a0, 0x0e) ^ gmul(a1, 0x0b) ^ gmul(a2, 0x0d) ^ gmul(a3, 0x09);
          s[i+1] = gmul(a0, 0x09) ^ gmul(a1, 0x0e) ^ gmul(a2, 0x0b) ^ gmul(a3, 0x0d);
          s[i+2] = gmul(a0, 0x0d) ^ gmul(a1, 0x09) ^ gmul(a2, 0x0e) ^ gmul(a3, 0x0b);
          s[i+3] = gmul(a0, 0x0b) ^ gmul(a1, 0x0d) ^ gmul(a2, 0x09) ^ gmul(a3, 0x0e);
        }
      }
    }
    out.set(s, ooff);
  }
  function aes128CbcEncryptPkcs7(plaintext, key, iv) {
    const w = aesKeyExpand128(key);
    const padLen = 16 - (plaintext.length % 16);
    const padded = B.alloc(plaintext.length + padLen, padLen);
    plaintext.copy(padded);
    const out = B.alloc(padded.length);
    let prev = iv;
    const block = new Uint8Array(16);
    for (let i = 0; i < padded.length; i += 16) {
      for (let j = 0; j < 16; j++) block[j] = padded[i + j] ^ prev[j];
      aesEncBlock(block, 0, out, i, w);
      prev = out.subarray(i, i + 16);
    }
    return out;
  }
  function aes128CbcDecryptRaw(ciphertext, key, iv) {
    const w = aesKeyExpand128(key);
    const blockCount = Math.floor(ciphertext.length / 16) * 16;
    const out = B.alloc(blockCount);
    let prev = iv;
    const dec = new Uint8Array(16);
    for (let i = 0; i < blockCount; i += 16) {
      aesDecBlock(ciphertext, i, dec, 0, w);
      for (let j = 0; j < 16; j++) out[i + j] = dec[j] ^ prev[j];
      prev = ciphertext.subarray(i, i + 16);
    }
    return out;
  }

  // --- 5. 纯 JS SM3 ---
  function sm3(input) {
    const source = B.isBuffer(input) ? input : B.from(input);
    const data = B.alloc(Math.ceil((source.length + 9) / 64) * 64);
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
    const digest = B.alloc(32);
    for (let i = 0; i < 8; i++) digest.writeUInt32BE(state[i], i * 4);
    return digest;
  }

  // --- 6. 红果全套签名与 Medusa 密码学 ---
  function u32(v) { return Number(v) >>> 0; }
  function rol32(v, c) { const n = c & 31; const x = u32(v); return u32((x << n) | (x >>> (32 - n))); }
  function ror32(v, c) { const n = c & 31; const x = u32(v); return u32((x >>> n) | (x << (32 - n))); }
  function ror64(v, c) { const n = BigInt(c) & 63n; const x = BigInt.asUintN(64, BigInt(v)); return BigInt.asUintN(64, (x >> n) | (x << (64n - n))); }
  function le32(v) { const b = B.alloc(4); b.writeUInt32LE(u32(v)); return b; }
  function be32(v) { const b = B.alloc(4); b.writeUInt32BE(u32(v)); return b; }
  function zigzag(v) { const n = BigInt(v); return n < 0n ? ((-n) * 2n - 1n) : n * 2n; }
  function varint(v) { let n = BigInt(v); const out = []; while (n > 127n) { out.push(Number((n & 127n) | 128n)); n >>= 7n; } out.push(Number(n)); return B.from(out); }
  function protoField(tag, value, type = 'string') {
    if (value === undefined || value === null || value === '') return B.alloc(0);
    if (type === 'bytes' || type === 'string' || type === 'message') {
      const body = type === 'bytes' ? B.from(value) : type === 'message' ? value : B.from(String(value));
      return B.concat([varint((BigInt(tag) << 3n) | 2n), varint(body.length), body]);
    }
    if (type === 'float') { const body = B.alloc(4); new DataView(body.buffer, body.byteOffset, 4).setFloat32(0, Number(value), true); return B.concat([varint((BigInt(tag) << 3n) | 5n), body]); }
    return B.concat([varint(BigInt(tag) << 3n), varint(type === 'sint' ? zigzag(value) : value)]);
  }
  function proto(fields) { return B.concat(fields.map(([tag, value, type]) => protoField(tag, value, type))); }
  function getIv(iv, data) { let value = u32(iv); for (let i = 0; i < data.length; i += 1) { if ((i & 1) === 0) value = u32((value >>> 4) ^ value ^ (value << 6) ^ data[i]); else value = u32(~((value >>> 7) ^ value ^ (data[i] | (value << 12)))); } return value; }
  function sumMd5(data) { let check = 0x20220420; for (let i = 0; i < 12; i += 1) { const temp = (i & 1) === 0 ? (check >>> 3) ^ check : (check >>> 5) ^ check; check = (i & 1) === 0 ? data[i] ^ (check << 7) : data[i] | (check << 11); if ((i & 1) !== 0) check = ~check; check = u32(check ^ temp); } return u32((check | 4) ^ 0x1000000); }

  const BRANCH2_SV = [0xa7aefe20,0x7149f1d6,0x47e4ca07,0xe9b58f67,0x93b924de,0xc614d0f5,0x38afe0ef,0xb2bbad73,0xe24444c3,0x9d3aec9b,0xdf7b37e4,0xd8b16d40,0xf8ac31b8,0x76b9a90b,0x31d833ee,0x953fce64,0x353595a4,0x4609c13b,0x36925008,0x8c6d0925,0x5df5c177,0x1cfbf52b,0x8a4fa7f0,0x114ca35e,0x8193f984,0x7a7a8733,0x316ab4d5,0x3c20cfc9,0xa6d84453,0x3a18500c,0x798ec47a,0x97a76b28,0x66c4ff96,0x51716443,0xdd2fc3b,0xb5696da7,0xbbeb3ac5,0x5c53d204,0xd32608ce,0x7279b9ec,0xf4188ecf,0xf7d793db,0x332cc491,0xab76ae15,0x9bebe727,0x18a01384,0x5be9f8a7,0x5f90a754,0x39b663c0,0x36673c83,0x7c92f514,0x9d7d94d7,0xe2e8d9aa,0x5f7e9ea9,0x7abd4551,0x569e05da,0x40a25632,0x3df5a9a5,0xbab37d80,0x454286dc,0x3f5d4e78,0x3d7b75d,0xb1fe4af7,0xa5ab26a3];
  const BRANCH2_ORDERS = B.from('0f0704000908030a060b050d0e010c020f05080c0009020103070e060b0a0d04060500070c000a04080f010b0d09020e060b02050403080101070a000d0c090e0d070e0f0b0208030c0509010004060a0d0902060f0b0a040807000c0503010e0c090f07060f030e020d0405010b0a000c050a090e0802040407030f01060b000b0f0408020a0700090d06010e03050c0b060a0508020c03070f0e090d0001040906080f050800040a0b030d01020c0e090d0c0604070a03030f00080105020e01000d0f090a0b0e0402080703060c0501080a0c0f0905060b000304020e070d04080f000c0f0e0d0a01060207090503040205080d0b0a0606000e0f070c09030a08040f000b01060d0c0709030e05020a070b050f00020e0108030d0c0609040d070f08050f06040b0a0e0c090002030d0c020704010b0e0e08060f09050003','hex');
  function md5V3Step(kind, a, b, c, d, m, shift, constant) { let f; if (kind === 0) f = (b & c) | ((~b) & d); else if (kind === 1) f = (b & d) | (c & (~d)); else if (kind === 2) f = b ^ c ^ d; else f = c ^ (b | (~d)); return u32(b + rol32(u32(a + f + m + constant), shift)); }
  function md5SumV3(message, countV2, orders, countV1) {
    const sv = BRANCH2_SV.map((v) => ror32(v, countV1));
    const start = [ror32(0x79e0f2fb, countV2), ror32(0xc8b52570, countV2), ror32(0xebc2f8cd, countV2), ror32(0x7c104d93, countV2)];
    const endCount = (countV2 + 6) & 255;
    const end = [ror32(0x19be4866, endCount), ror32(0xe85986b4, endCount), ror32(0xe19b326e, endCount), ror32(0x71d1d7d4, endCount)];
    const m = []; for (let i = 0; i < 16; i += 1) m.push(message.readUInt32LE(i * 4));
    let [a, b, c, d] = start;
    const run = (kind, ordersBuf, shifts, offset) => {
      for (let i = 0; i < 16; i += 1) {
        const phase = i & 3;
        const mVal = m[ordersBuf[offset + i]];
        const svVal = sv[offset + i];
        const next = phase === 0 ? md5V3Step(kind, a, b, c, d, mVal, shifts[i], svVal)
          : phase === 1 ? md5V3Step(kind, d, a, b, c, mVal, shifts[i], svVal)
          : phase === 2 ? md5V3Step(kind, c, d, a, b, mVal, shifts[i], svVal)
          : md5V3Step(kind, b, c, d, a, mVal, shifts[i], svVal);
        if (phase === 0) a = next; else if (phase === 1) d = next; else if (phase === 2) c = next; else b = next;
      }
    };
    run(0, orders, [7,12,17,22,7,12,17,22,7,12,17,22,7,12,17,22], 0);
    run(1, orders, [5,9,14,20,5,9,14,20,5,9,14,20,5,9,14,20], 16);
    run(2, orders, [4,11,16,23,4,11,16,23,4,11,16,23,4,11,16,23], 32);
    run(3, orders, [6,10,15,21,6,10,15,21,6,10,15,21,6,10,15,21], 48);
    const ret = B.alloc(16);
    ret.writeUInt32LE(u32((start[0] + a) ^ end[0]), 0);
    ret.writeUInt32LE(u32((start[1] + b) ^ end[1]), 4);
    ret.writeUInt32LE(u32((start[2] + c) ^ end[2]), 8);
    ret.writeUInt32LE(u32((start[3] + d) ^ end[3]), 12);
    return B.concat([ret, le32(sumMd5(ret))]);
  }
  function branch2F13(iv, querySm3, bodyMd5, tsBytes, khronos) {
    const v = (iv & 13) * 86; const ivV0 = ((v >>> 15) & 255) + ((v >>> 8) & 255);
    const n1 = [0x8980f29b,0xeb549c7f,0xb08726db,0xd40cb5e6,0xe8f559e4][ivV0];
    const countV1 = (n1 + khronos + 1) & 255; const countV2 = u32(n1 + khronos);
    const shift = (countV2 + 5) & 7;
    const seed = [0x84,0x96,0x77,0x9d,0xd4,0x15,0x0b,0xf8];
    const pad = B.from(seed.map((val) => ((val | (val << 8)) >> shift) & 255));
    const input = B.concat([querySm3, bodyMd5, tsBytes, pad, B.from('a0010000','hex')]);
    return md5SumV3(input, countV2, BRANCH2_ORDERS.subarray(ivV0 << 6, (ivV0 + 1) << 6), countV1);
  }
  function bxor(a, b) { const out = B.alloc(Math.min(a.length, b.length)); for (let i = 0; i < out.length; i += 1) out[i] = a[i] ^ b[i]; return out; }
  function hashF13(querySm3, bodyMd5, tsBytes, khronos) {
    const iv = getIv(getIv(getIv(0x20230928, querySm3), bodyMd5), tsBytes);
    const low = iv & 15; const ivV0 = (low * 171) >> 9; const branch = low - ivV0 * 3;
    if (branch === 2) return branch2F13(iv, querySm3, bodyMd5, tsBytes, khronos);
    if (branch !== 0) return B.concat([querySm3.subarray(0, 16), bodyMd5, le32(sumMd5(B.concat([querySm3, bodyMd5]))) ]);
    const ivV1List = [0xc4a78580, 0xb3c0fd39, 0xc58c5686, 0xc9aa3ba7, 0xf5a7adf2, 0x963c2ed1];
    const ivV1 = ivV1List[ivV0]; const countV1 = (ivV1 + khronos + 1) & 255; const countV2 = u32(ivV1 + khronos);
    const tt02 = [0xebb64faf,0x7aadcc2,0xcf3187bf,0xe01138ff,0x6d0bfcff,0x5a30a3be,0xb41ad638,0x34180eb8,0xf233eb6f,0xb1a584cc,0xccc30dc7,0x47d1db51,0xd55653de,0x70a84fa1,0x57473c12,0xf76f0288,0x2c077f0a,0xda0dcad0,0xfbb86f6c,0xfdc4cf00,0x688a020d,0xe676c6a6,0x8cd6338b,0x1a3c8d0e,0xcce8b06b,0x6ad0ed0b,0xa0522717,0xdc71ac83,0x2285db71,0xd5b4dda6,0x736f8650,0x6560306c,0x617ce2a6,0xe423417e,0xa40e143,0x544e4032,0x88dffb2a,0x716c1ae0,0x4c467a88,0x5b23bb3,0xe1d0b866,0xbaa3dcb8,0xae3374d3,0xc3381a50,0x1702f75b,0xfe6da368,0xf0b4cf48,0x4e0ffbb8,0x72aad10d,0x26c53a3d,0xf2bce0f6,0xb4557581,0x4a257fdd,0x8c3182a2,0xab0b3b86,0x3d5dfb14,0x4f103634,0xd37b52d7,0x444eff16,0xeb0a33d1,0x6ca86f6e,0x284ba7,0x8387cfa,0x5fb37586];
    const tt = tt02.map((val) => ror32(val, countV1)); const n0 = (countV2 + 2) & 7;
    const seed = [0xfa,0x45,0x61,0xd7]; const pad = B.from(seed.map((val) => ((val | (val << 8)) >> n0) & 255));
    const data = B.concat([querySm3, bodyMd5, tsBytes, pad, B.from('00000000000001a0','hex')]);
    const di = []; for (let i = 0; i < data.length; i += 4) di.push(data.readUInt32BE(i));
    let di0 = di[0];
    for (let i = 0; i < 112; i += 1) {
      const di1 = di[i + 1]; const di14 = di[i + 14];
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
      const n7 = u32(n5+n6); const old = d[chosen[9]];
      d.unshift(d.pop()); d[chosen[10]]=u32(n7+n4); d[chosen[8]]=u32(old+n4);
    }
    const ret = B.alloc(32); for (let i = 0; i < 8; i += 1) ret.writeUInt32BE(u32(d[i]+init[i]), i*4);
    const folded = bxor(ret.subarray(0,16), ret.subarray(16)); folded.copy(ret,0);
    return B.concat([ret.subarray(0,16), le32(sumMd5(ret.subarray(0,16)))]);
  }
  const PROCESS_NONCE = getRandomBytes(18).toString('base64').replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  const PROCESS_STARTED = Date.now();
  function deviceProto(deviceId) { return proto([[1,1,'sint'],[2,2,'sint'],[3,'8662'],[4,deviceId],[5,PROCESS_NONCE],[6,'!noperm!'],[7,-888888,'sint'],[8,-888888,'sint'],[9,3,'sint'],[10,-888888,'sint'],[11,'!notset!'],[12,'Asia/Shanghai,8'],[13,'zh_CN'],[14,4,'sint'],[16,0,'float'],[17,0,'float'],[18,0,'float'],[19,0,'float'],[20,0,'float'],[21,0,'float'],[22,'16'],[23,41,'sint'],[24,36,'sint'],[25,PROCESS_STARTED,'sint'],[26,PROCESS_STARTED,'sint'],[27,PROCESS_STARTED,'sint'],[28,PROCESS_STARTED,'sint'],[29,-1,'sint'],[30,'25053RT47C'],[31,'Redmi'],[32,'25053RT47C'],[33,'25053RT47C'],[34,'Xiaomi'],[35,'Redmi'],[36,'Redmi'],[38,31,'sint']]); }
  const SBOX = B.from('+n0Ia5xZs0sEXznQOEqRmQBnpiCf9U2Ccybu3xhmgzOAAxn72f6uqqmwUsYL83klTni0NqxdGieeiNu9PGPsSRXBMB/cuFbUbM3KCUPINaPvHvSW0vwOcnuUhNHqRVpiAj/TEoE0K91+5ijypUYTATsh9mE3KSoN7Yyvv51cuyR2D3XkU4nhmI2xmmVwT1RMWKtub4sjxAcRDLrPoKSO2AU9FLLadMPX577Wf95IFj6FkKFVt3dCIsmGUC4X+WQxLJvxbRxEaOPpqJOXyzJX6+Vxaq3AzMfF/WAdoi1Hp+JRaV56zgpBtpWP97mH4DoGEIq1+FvV8LyS/3wvwugbQOwb2r26mJEMsiuDQTRn+wrYdrVGBVlhI3WQhyrjUBVMrLF5667llUcEaPCGPVGLD8qO5LlO8hKCvA7V9+8oJc9bXelqVQLhM76T5/WtnT45JKji+hdX0HoNCDDWuKON/QeaxB5uImSX0h2wv0VmP2zd2yeApxHcpsVS+MC2yFwAc2B7oBkTqsk1SEvTpM2fmfMQREBUfin0Bh+iq6EvPPavhWI2IX9e3yAas7Tm/3KEj2UmlFp36kN4x0rMLBRrxuh0U/zUHM4xcAMYjJY4MonxOl/X+alpt2M3WMI7w3HLnpIBigtNiJu7T21v4P6lSd5WFgntnMEt7oF92XzRLkJbTcGmXepE/UVOG6E/0YnhfS+q26utWcuxzpooyeD2cDlK1/8w9d28VzsRjbLuALbmGlp8+d7EzS6Au7lMpZ+ECMZvQmzwJ+eLOpxR+2chdUExp8ogQyq3v9l68rX4jCwjg0+PYKAEEzcU4wHFY2ZcdIHfWL1okD3SszT0GZMyKdZJrg1L2AeerB4tC0C4crp2EHGo5FYdSP7lwkeR2ocmnR+Ia8CYviUJlzOjhRZef9xuVOn3qcjow3fQgivsAmKKkg4+sA8F8/GWeDiGNhg8JM8KtFPMYWWkx5TVFX5t73kiNRJqjlIGVXtGZFCV4gzt0xcDopuZ6xz8r9Rzafpf9ywev8jh8592gHFIqpStZPuJxmDDMrNN0uBE3V+oscdoIzTJbRJ/t+sVvqnReJOgDJKk10fjisJwqyZBmnmn2BSFj8BvVtCMEbkuPOKdzw7eA11GPs04Qw8zWtkaZWwiO/wwpojqN6K0jY5RnNZA7vn4hPSul+nKCkVnVwQvg1zVxcSCtqORmB9KrJaBbssbCQivGJVJfVTt+hYxOtq4ZvWl8f4QAQZ0zGPffCgl9s6yT4vlvIdpu4YhBwA25wtQWZsc6GJYGWHyvSdeuh3mmUI9DSq13Fsp8C1MU3tqc04/df9LoTUXVXI5INOw/e8C7Hd+5CvbkMEFnnrUUmskEw==','base64');
  function xorBytes(a, b) { const out = B.from(a); for (let i = 0; i < out.length; i += 1) out[i] ^= b[i % b.length]; return out; }
  function matrix(bytes) { return Array.from({ length: 4 }, (_v, i) => Array.from(bytes.subarray(i * 4, i * 4 + 4))); }
  function flat(rows) { return B.from(rows.flat()); }
  function aesMix(rows) { for (let i = 0; i < 4; i += 1) { const t=rows[0][i]^rows[1][i]^rows[2][i]^rows[3][i]; const u=rows[0][i]; const xt=(x)=>((x<<1)^((x&128)?0x1b:0))&255; rows[0][i]^=t^xt(rows[0][i]^rows[1][i]); rows[1][i]^=t^xt(rows[1][i]^rows[2][i]); rows[2][i]^=t^xt(rows[2][i]^rows[3][i]); rows[3][i]^=t^xt(rows[3][i]^u); } }
  class AesV3 {
    constructor(key, khronos) {
      this.wordSize=khronos&3; this.box=SBOX.subarray(this.wordSize*256,(this.wordSize+1)*256);
      this.con=[[1,0,2,3],[1,3,0,2],[0,1,3,2],[1,0,2,3]][this.wordSize];
      this.con2=[[1,0,2,3],[2,0,3,1],[0,1,3,2],[1,0,2,3]][this.wordSize];
      this.order=[[0,9,14,11,4,13,2,7,8,1,6,15,12,5,10,3],[0,9,14,15,4,13,2,7,8,1,6,3,12,5,10,11],[0,9,14,7,4,13,2,11,8,1,6,3,12,5,10,15],[0,9,14,11,4,13,2,7,8,1,6,15,12,5,10,3]][this.wordSize];
      const init=[0xca025ddc,0x823dc546,0xc9420583,0xc298225f][this.wordSize];
      const initial=B.alloc(16); for(let i=0;i<4;i+=1)initial.writeUInt32LE(init,i*4);
      const mk=xorBytes(initial,key); const expanded=B.concat([mk,B.alloc(32)]);
      let rounds=8;
      for(let i=4;i<12;i+=1){
        let at=4*(i-1);let a=expanded[at],b=expanded[at+1],c=expanded[at+2],d=expanded[at+3];
        if((i&3)===0){const t=(u32(init>>((rounds&24)))^this.box[b])&255;b=this.box[c];c=this.box[d];d=this.box[a];a=t;}
        rounds+=2;expanded[at+4]=a^expanded[at-12];expanded[at+5]=b^expanded[at-11];expanded[at+6]=c^expanded[at-10];expanded[at+7]=d^expanded[at-9];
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
      const source=B.from(data); const plaintext=B.alloc(32);
      for(let i=0;i<31;i+=1){const at=i*8;const n0=(source[at]>>4)&2;const n1=n0|(source[at+1]&64);const n2=n1|((source[at+2]>>2)&1);const n3=n2|((source[at+3]<<3)&128);const n4=n3|((source[at+4]>>1)&4);const n5=n4|((source[at+5]<<3)&16);const n6=n5|((source[at+6]<<5)&32);plaintext[i]=n6|((source[at+7]>>4)&8);}
      plaintext[31]=1; const blocks=[]; let previous=B.from(iv);
      for(let i=0;i<plaintext.length;i+=16){const value=this.block(xorBytes(plaintext.subarray(i,i+16),previous));blocks.push(value);previous=value;}
      const key=B.concat(blocks); const out=B.from(source);
      for(let i=0;i<31;i+=1){const at=i*8; const k=key[i]; out[at]&=0xdf;out[at]|=(k<<4)&32;out[at+1]&=0xbf;out[at+1]|=k&64;out[at+2]&=0xfb;out[at+2]|=(k<<2)&4;out[at+3]&=0xef;out[at+3]|=(k>>3)&16;out[at+4]&=0xf7;out[at+4]|=(k+k)&8;out[at+5]&=0xfd;out[at+5]|=(k>>3)&2;out[at+6]&=0xfe;out[at+6]|=(k>>5)&1;out[at+7]&=0x7f;out[at+7]|=(k<<4)&128;}
      return B.concat([key.subarray(-1),out]);
    }
  }
  function xmxor(data, key) {
    const encoded=B.alloc(data.length);
    for(let i=0;i<data.length;i+=1){
      const at=(i*4)&28;const d0=key[at],d1=key[at+1];
      let d2=((((data[i]<<4)|(data[i]>>>4))&255)+d0);
      d2=(~d2)^d1;d2=((((d2&255)<<3)|((d2&255)>>>5))&255);
      d2=(d2+d1)&255;d2=(d2^d0)&255;encoded[data.length-i-1]=(~d2)&255;
    }
    let last=encoded[encoded.length-1]^encoded[encoded.length-2];const first=encoded[0];
    encoded[0]=(~last+first)&255;
    encoded[1]=((encoded[0]^encoded[encoded.length-1]^254)+encoded[1])&255;
    encoded[2]=(encoded[2]+((last-first)^(((encoded[1]<<3)|(encoded[1]>>>5))&255)^2))&255;
    for(let i=0;i<encoded.length-4;i+=1){const temp=(((encoded[i+2]<<3)|(encoded[i+2]>>>5))&255)^encoded[i+1]^(i+3);encoded[i+3]=(~temp+encoded[i+3])&255;}
    encoded[encoded.length-1]^=encoded[encoded.length-2];
    let sum=0;for(let i=0;i<encoded.length-1;i+=1)sum+=encoded[i+1];
    encoded[0]=((encoded[0]^encoded[1])+sum)&255;
    return encoded;
  }
  function keyHash(signKey, random) {
    const input=B.concat([signKey,le32(random),signKey]); const hash=sm3(input);
    const d1=(random>>16)&255; let d2=((d1<<11)|(random>>>24))^(d1>>5)^d1; d2=(~d2)>>>0;
    return [hash,le32(d2)];
  }
  function buildMedusa(url, body, khronos, device) {
    const bodyMd5 = body ? md5DigestBuffer(body) : B.alloc(16);
    const querySm3 = sm3(url.split('?')[1]);
    const ts = le32(khronos);
    const queryBodyTs = hashF13(querySm3, bodyMd5, ts, khronos);
    const nested = proto([[1,111,'sint'],[2,10,'sint'],[3,694367,'sint'],[5,586952199,'sint']]);
    const messageRand = Math.floor(Math.random()*0x100000000);
    const envLaunch = Math.floor(Math.random()*21)+100;
    const envPid = Math.floor(Math.random()*2000)+10001;
    const env = proto([[1,envLaunch,'sint'],[2,146331399,'sint'],[3,146331396,'sint'],[5,7,'sint'],[6,'v04.06.04.03-bugfix'],[7,envPid,'sint'],[12,deviceProto(device.device_id),'message'],[13,proto([[1,Math.floor(Date.now()/1000),'sint'],[2,-2,'sint'],[4,200,'sint']]),'message'],[14,device.version_name||'7.3.9.32']]);
    const queryHash = sm3(B.concat([B.from(url.split('?')[1]),bodyMd5,B.from('none')]));
    const message = proto([[1,B.from('f7e85ffad7d7dc3bd62ac87057cf6118','hex'),'bytes'],[2,3,'sint'],[3,messageRand,'sint'],[4,'8662'],[5,device.device_id],[6,'1588093228'],[7,device.version_name||'7.3.9.32'],[8,'v04.06.04-ml-android'],[9,67503104,'sint'],[10,B.from('4001000000000000','hex'),'bytes'],[12,khronos,'sint'],[13,queryBodyTs,'bytes'],[14,querySm3.subarray(0,6),'bytes'],[15,nested,'message'],[16,PROCESS_NONCE],[17,khronos,'sint'],[19,queryHash,'bytes'],[20,'none'],[21,312,'sint'],[23,env,'message'],[24,'{"cmr":16777216,"cmr2":16777216,"un_h":1879194040,"vpn":0,"kd":0,"fkd":3672518972,"pd":-1872573247,"dyn":"","do":0,"tk":true}']]);
    const random = Math.floor(Math.random()*0x100000000);
    const [hash,seed] = keyHash(B.from('8ebdfa3806ecc5cee79423e6029ed82540bc2218bb7eaef71cb691f7aa8aa2f5','hex'), random);
    let transformed = xmxor(message, hash);
    transformed = B.concat([B.from('4001000000000000','hex'),transformed]).reverse();
    for(let i=0;i<transformed.length;i+=1) transformed[i]^=seed[(~i)&3];
    const check=((querySm3[0]&63)<<14)|0x18000001|((queryBodyTs[0]&63)<<8);
    const xmRand=Math.floor(Math.random()*0x100000000);
    const packed=B.concat([B.from([0x35]),le32(xmRand),le32(check),transformed,B.from([(random>>16)&255,(random>>24)&255])]);
    const encrypted=new AesV3(B.from('f1593376766ea98d34f31b057a9d5be4','hex'),khronos).encrypt(packed,B.from('1fe109a4125283f418de9e051a969e12','hex'));
    const version=B.from('03000000f7e85ffad7d7dc3bd62ac87057cf6118','hex');
    const prefix=B.alloc(20);
    for(let i=0;i<20;i+=4) prefix.writeUInt32LE(u32(version.readUInt32LE(i)^khronos),i);
    return B.concat([prefix,B.from([random&255,(random>>8)&255,0,1]),encrypted]).toString('base64');
  }
  function reverseBits(v) { let r = 0; for (let i = 0; i < 8; i += 1) r = (r << 1) | ((v >> i) & 1); return r; }
  function rc4Gorgon(data, key) {
    const s = Array.from({ length: 256 }, (_v, i) => i); let j = 0;
    for (let i = 0; i < 256; i += 1) { j = (j + s[i] + key[i % key.length]) & 255; s[i] = s[j]; }
    let i = 0; j = 0;
    return B.from(data.map((val) => { i = (i + 1) & 255; const x = s[i]; j += x; const y = s[j & 255]; s[i] = y; return val ^ s[(y + y) & 255]; }));
  }
  function xGorgon(query, body, timestamp, random) {
    const sdk = B.alloc(4); sdk.writeUInt32LE(67503104);
    const input = B.concat([md5DigestBuffer(query).subarray(0, 4), body ? md5DigestBuffer(body).subarray(0, 4) : B.alloc(4), B.alloc(4), sdk, be32(timestamp)]);
    const key = [0x4a, 0x40, 0x16, (random >> 8) & 255, 0x47, 0x6c, 0x01, random & 255];
    const out = rc4Gorgon([...input], key);
    for (let i = 0; i < out.length; i += 1) { let val = out[i]; val = ((val >> 4) | (val << 4)) & 255; const next = i + 1 < out.length ? out[i + 1] : out[0]; out[i] = (~(reverseBits((next ^ val) & 255) ^ 20)) & 255; }
    return B.concat([B.from('8404', 'hex'), B.from([random & 255, (random >> 8) & 255, 0x40, 0x01]), out]).toString('hex');
  }
  function helios(khronos) {
    const random = Math.floor(Math.random() * 0x100000000);
    const data = B.concat([le32(random), B.from('8662')]);
    const ascii = B.from(pureJsMd5(data), 'ascii');
    const words = []; for (let i = 0; i < 4; i += 1) words.push(ascii.readBigUInt64LE(i * 8));
    const table = [words[0]]; let b0 = words[0], b8 = words[1]; words.splice(0, 2);
    for (let i = 0; i < 34; i += 1) {
      let x8 = BigInt.asUintN(64, ror64(b8, 8) + b0); x8 = BigInt.asUintN(64, x8 ^ BigInt(i));
      words.push(x8); x8 = BigInt.asUintN(64, x8 ^ ror64(b0, 61)); table.push(x8); b0 = x8; b8 = words.shift();
    }
    const text = B.from(`${khronos}-1588093228-8662`);
    const pad = B.alloc(Math.ceil((text.length + 1) / 16) * 16, 16 - (text.length % 16)); text.copy(pad);
    const output = [];
    for (let at = 0; at < pad.length; at += 16) {
      let a = pad.readBigUInt64LE(at), b = pad.readBigUInt64LE(at + 8);
      for (let i = 0; i < 34; i += 1) { b = BigInt.asUintN(64, table[i] ^ (a + ror64(b, 8))); a = BigInt.asUintN(64, b ^ ror64(a, 61)); }
      const block = B.alloc(16); block.writeBigUInt64LE(a); block.writeBigUInt64LE(b, 8); output.push(block);
    }
    return B.concat([le32(random), ...output]).toString('base64');
  }

  function pythonUrlEncode(values) {
    return Object.entries(values).map(([key, value]) => {
      const encode = (item) => encodeURIComponent(String(item == null ? '' : item))
        .replace(/[!'()]/g, (ch) => `%${ch.charCodeAt(0).toString(16).toUpperCase()}`);
      return `${encode(key)}=${encode(value)}`;
    }).join('&');
  }
  function branchOf(url, body, khronos) {
    const bodyMd5 = body ? md5DigestBuffer(body) : B.alloc(16);
    const q = sm3(url.split('?')[1]);
    const iv = getIv(getIv(getIv(0x20230928, q), bodyMd5), le32(khronos));
    const low = iv & 15;
    return low - (((low * 171) >> 9) * 3);
  }

  const DEVICE_BASE = {
    ac: 'wifi', channel: 'update_64', aid: '8662', app_name: 'novelread',
    version_code: '73932', version_name: '7.3.9.32', device_platform: 'android', os: 'android',
    ssmix: 'a', device_type: '25053RT47C', device_brand: 'Redmi', language: 'zh', os_api: '36',
    os_version: '16', manifest_version_code: '73932', resolution: '1280*2772', dpi: '520',
    update_version_code: '73932', host_abi: 'arm64-v8a', dragon_device_type: 'phone', pv_player: '73932',
    compliance_status: '0', need_personal_recommend: '1', player_so_load: '1', is_android_pad_screen: '0',
  };
  const PLAYBACK_UA = 'com.phoenix.read/71532 (Linux; U; Android 9; SM-N9860; Build/PQ3A.190705.10241111;tt-ok/3.12.13.20)';
  const VIDEO_UA = 'com.phoenix.read/71332 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3; Cronet/TTNetVersion:04657795 2026-01-23 QuicVersion:c67e9834 2025-09-08)';
  const SEARCH_UA = 'com.phoenix.read/72232 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3)';
  const SEARCH_API = 'https://api5-normal-sinfonlinea.fqnovel.com/reading/bookapi/search/tab/v';
  const KDF_SALT = B.from('4dd4c2e6b83162090e52b3c7a6733ba41cb2462b829ab58a196b39db57177524f49baf7f08e8d68d26a72e37c1a95a2f1f05a51892aef2949732b62a38aadd58', 'hex');

  function preserveLargeJsonIntegers(raw, fields) {
    if (typeof raw !== 'string') return raw;
    const names = (fields || []).map(f => String(f).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|');
    if (!names) return raw;
    const pattern = new RegExp(`("(?:${names})"\\s*:\\s*)(-?\\d{16,})(?=\\s*[,}\\]])`, 'g');
    return raw.replace(pattern, '$1"$2"');
  }

  const MASK64_U = 0xffffffffffffffffn;
  const u64Arg = (x) => BigInt.asUintN(64, BigInt(x));
  const rotl64Arg = (x, n) => {
    const v = u64Arg(x);
    const k = BigInt(n & 63);
    return k === 0n ? v : (((v << k) | (v >> (64n - k))) & MASK64_U);
  };
  const rotr64Arg = (x, n) => {
    const v = u64Arg(x);
    const k = BigInt(n & 63);
    return k === 0n ? v : (((v >> k) | (v << (64n - k))) & MASK64_U);
  };
  const le64Buf = (x) => {
    const b = B.alloc(8);
    b.writeBigUInt64LE(u64Arg(x), 0);
    return b;
  };

  class ArgusProtoBuf {
    constructor() { this.chunks = []; }
    _varint(v) {
      let n = BigInt(v) & 0xffffffffn;
      const out = [];
      while (n >= 128n) { out.push(Number((n & 127n) | 128n)); n >>= 7n; }
      out.push(Number(n & 127n));
      return B.from(out);
    }
    putVarint(idx, v) {
      this.chunks.push(this._varint((BigInt(idx) << 3n) | 0n), this._varint(v));
      return this;
    }
    putBytes(idx, buf) {
      const b = B.isBuffer(buf) ? buf : B.from(buf);
      this.chunks.push(this._varint((BigInt(idx) << 3n) | 2n), this._varint(b.length), b);
      return this;
    }
    putUtf8(idx, s) { return this.putBytes(idx, B.from(String(s), 'utf8')); }
    putProtobuf(idx, pb) { return this.putBytes(idx, pb.toBuf()); }
    toBuf() { return B.concat(this.chunks); }
  }

  const SIMON_Z_CONST = 0x3DC94C3A046D678Bn;
  function simonKeyExpand(k) {
    const key = k.slice();
    for (let i = 4; i < 72; i++) {
      let tmp = rotr64Arg(key[i - 1], 3);
      tmp ^= key[i - 3];
      tmp ^= rotr64Arg(tmp, 1);
      const bit = (SIMON_Z_CONST >> BigInt((i - 4) % 62)) & 1n;
      key.push((u64Arg(~key[i - 4]) ^ tmp ^ bit ^ 3n) & MASK64_U);
    }
    return key;
  }
  function simonEncrypt64(xInput, x1Input, k) {
    const key = simonKeyExpand(k);
    let xi = u64Arg(xInput), xi1 = u64Arg(x1Input);
    for (let i = 0; i < key.length; i++) {
      const tmp = xi1;
      const f = rotl64Arg(xi1, 1) & rotl64Arg(xi1, 8);
      xi1 = (xi ^ f ^ rotl64Arg(xi1, 2) ^ key[i]) & MASK64_U;
      xi = tmp;
    }
    return [xi, xi1];
  }

  const ARGUS_SIGN_KEY = B.from('fc78e0a9657a0c748ce51559903ccf03510e51d3cff232d71343e88a321c5304', 'hex');
  const ARGUS_AES_KEY = B.from('d31e3718288a1027baab59f146a09a9c', 'hex');
  const ARGUS_AES_IV = B.from('ea180a0336ed352fcd24e4d50018ae54', 'hex');
  const ARGUS_MAGIC8 = B.from([0xf2, 0xf7, 0xfc, 0xff, 0xf2, 0xf7, 0xfc, 0xff]);
  const ARGUS_TAIL9 = B.from([0xea, 0xfb, 0x2c, 0xfe, 0x85, 0x68, 0x51, 0x91, 0x54]);

  function argusSign551(query, stubHex, ts, aid, licenseId, deviceId, installId, randField, versionName) {
    const bodyHash = !stubHex ? sm3(B.alloc(16)).subarray(0, 6) : sm3(B.from(stubHex, 'hex')).subarray(0, 6);
    const queryHash = !query ? sm3(B.alloc(16)).subarray(0, 6) : sm3(B.from(query, 'utf8')).subarray(0, 6);
    const bean = new ArgusProtoBuf();
    bean.putVarint(1, 1077940818);
    bean.putVarint(2, 2);
    bean.putVarint(3, BigInt(randField) & 0xffffffffn);
    bean.putUtf8(4, String(aid || 1967));
    bean.putUtf8(5, String(deviceId || ''));
    bean.putUtf8(6, String(licenseId || 1611921764));
    bean.putUtf8(7, String(versionName || ''));
    bean.putUtf8(8, 'v04.04.05-ov-android');
    bean.putVarint(9, 134744640);
    bean.putBytes(10, B.alloc(8));
    bean.putVarint(11, 0);
    bean.putVarint(12, (BigInt(ts) << 1n) & 0xffffffffn);
    bean.putBytes(13, bodyHash);
    bean.putBytes(14, queryHash);
    const sub15 = new ArgusProtoBuf().putVarint(1, 1).putVarint(2, 1).putVarint(3, 1).putVarint(7, 0xC792ECCC);
    bean.putProtobuf(15, sub15);
    bean.putUtf8(16, String(installId || ''));
    bean.putUtf8(20, 'none');
    bean.putVarint(21, 738);
    const sub23 = new ArgusProtoBuf().putUtf8(1, 'NX551J').putVarint(2, 8196).putVarint(4, 0x80E0D800);
    bean.putProtobuf(23, sub23);
    bean.putVarint(25, 2);

    const pbRaw = bean.toBuf();
    const padLen = 16 - (pbRaw.length % 16);
    const pb = B.concat([pbRaw, B.alloc(padLen, padLen)]);
    const k = [0, 1, 2, 3].map(i => ARGUS_SIGN_KEY.readBigUInt64LE(i * 8));
    const encPb = B.alloc(pb.length);
    for (let i = 0; i < pb.length; i += 16) {
      const ct = simonEncrypt64(pb.readBigUInt64LE(i), pb.readBigUInt64LE(i + 8), k);
      le64Buf(ct[0]).copy(encPb, i);
      le64Buf(ct[1]).copy(encPb, i + 8);
    }
    const buf = B.concat([ARGUS_MAGIC8, encPb, ARGUS_TAIL9]);
    for (let i = 8; i < buf.length; i++) buf[i] ^= ARGUS_MAGIC8[i % 8];
    buf.reverse();
    const encrypted = aes128CbcEncryptPkcs7(B.concat([buf, B.from('ao', 'ascii')]), ARGUS_AES_KEY, ARGUS_AES_IV);
    return B.concat([B.from([0xf2, 0x81]), encrypted]).toString('base64');
  }

  function ladonEncryptArx(khronos, lcId, aid) {
    const randomBytes = getRandomBytes(4);
    const data = B.from(`${khronos}-${lcId}-${aid}`, 'utf8');
    const md5Hex = B.from(pureJsMd5(B.concat([randomBytes, B.from(String(aid), 'utf8')])), 'utf8');
    const ht = B.alloc(288);
    md5Hex.copy(ht, 0, 0, 32);
    let b0 = ht.readBigUInt64LE(0), b8 = ht.readBigUInt64LE(8);
    const temp = [ht.readBigUInt64LE(16), ht.readBigUInt64LE(24)];
    for (let i = 0; i < 34; i++) {
      let x8 = ((rotr64Arg(b8, 8) + b0) & MASK64_U) ^ BigInt(i);
      temp.push(x8);
      x8 = (x8 ^ rotl64Arg(b0, 3)) & MASK64_U;
      le64Buf(x8).copy(ht, (i + 1) * 8);
      b0 = x8;
      b8 = temp.shift();
    }
    const table = Array.from({ length: 36 }, (_, i) => ht.readBigUInt64LE(i * 8));
    const padLen = 16 - (data.length % 16);
    const input = B.concat([data, B.alloc(padLen, padLen)]);
    const out = B.alloc(input.length);
    for (let at = 0; at < input.length; at += 16) {
      let d0 = input.readBigUInt64LE(at), d1 = input.readBigUInt64LE(at + 8);
      for (let i = 0; i < 34; i++) {
        d1 = (table[i] ^ ((d0 + rotr64Arg(d1, 8)) & MASK64_U)) & MASK64_U;
        d0 = (d1 ^ rotl64Arg(d0, 3)) & MASK64_U;
      }
      le64Buf(d0).copy(out, at);
      le64Buf(d1).copy(out, at + 8);
    }
    return B.concat([randomBytes, out]).toString('base64');
  }

  function signPlaybackRequest(base, values, body = null, device = {}) {
    const bodyBuffer = body == null ? null : (B.isBuffer(body) ? body : B.from(body));
    const now = Date.now();
    const ts = Math.floor(now / 1000);
    const ticket = now;
    const query = pythonUrlEncode({ ...values, _rticket: String(ticket) });
    const url = `${base}?${query}`;
    const aid = Number(values.aid || 8662) || 8662;
    const stubHex = bodyBuffer ? md5Upper(bodyBuffer) : '';
    const headers = {
      'User-Agent': values.aid === '1967' ? 'com.dragon.read' : VIDEO_UA,
      'Accept': 'application/json; charset=utf-8,application/x-protobuf',
      'x-ss-req-ticket': String(ts * 1000),
      'x-khronos': String(ts),
      'x-ladon': ladonEncryptArx(ts, 1611921764, aid),
      'x-argus': argusSign551(query, stubHex, ts, aid, 1611921764, values.device_id || (device && device.device_id) || '', '', Math.floor(Math.random() * 0xffffffff), values.version_name || (device && device.version_name) || ''),
    };
    if (device && device.cookie) headers['Cookie'] = device.cookie;
    if (bodyBuffer) {
      headers['Content-Type'] = 'application/json; charset=utf-8';
      headers['x-ss-stub'] = stubHex;
    }
    return { url, headers, body: bodyBuffer ? bodyBuffer.toString('utf8') : '' };
  }

  // 解密 spade_a -> 16 字节 CENC AES-CTR Key
  function deriveContentKey(value) {
    try {
      const raw = B.from(String(value || '').trim().replace(/-/g, '+').replace(/_/g, '/'), 'base64');
      if (raw.length < 3) return null;
      let v8 = raw.length - (raw[0] ^ raw[1] ^ raw[2]) + 47;
      v8 = Math.min(v8, raw.length - 1);
      if (v8 < 33) return null;
      const work = B.from(raw.subarray(1, 1 + v8));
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

  // 解密被 key_seed AES-CBC 加密的播放直链 URL
  function decryptSpadeUrl(value, seedB64) {
    const encoded = String(value || '').trim();
    if (!encoded) return '';
    if (encoded.startsWith('http://') || encoded.startsWith('https://')) {
      return encoded.replace(/\\\//g, '/').replace(/\\u0026/g, '&').replace(/&amp;/g, '&');
    }
    const raw = B.from(encoded, 'base64');
    if (raw.length < 5 || raw[0] !== 0xa8 || raw[2] !== 0x01 || raw[3] !== 0x00) {
      throw new Error('spade URL format invalid');
    }
    const cipherLen = Math.floor((raw.length - 4) / 16) * 16;
    if (!cipherLen) throw new Error('spade URL empty block');
    const seed = B.from(String(seedB64), 'base64');
    const h1 = sha512(seed);
    const h2 = sha512(B.concat([h1, KDF_SALT]));
    let plaintext = aes128CbcDecryptRaw(raw.subarray(4, 4 + cipherLen), h2.subarray(0, 16), h2.subarray(16, 32));
    if (plaintext.length) {
      const padding = plaintext[plaintext.length - 1];
      if (padding >= 1 && padding <= 16 && padding <= plaintext.length) {
        plaintext = plaintext.subarray(0, plaintext.length - padding);
      }
    }
    while (plaintext.length && plaintext[plaintext.length - 1] === 0) {
      plaintext = plaintext.subarray(0, plaintext.length - 1);
    }
    return plaintext.toString('utf8').replace(/\\\//g, '/').replace(/\\u0026/g, '&').replace(/&amp;/g, '&');
  }

  function cleanUrl(v) {
    return String(v || '').trim().replace(/\\\//g, '/').replace(/\\u0026/g, '&').replace(/&amp;/g, '&');
  }

  // --- 7. 对外统一规则引擎接口 ---
  const HongguoRuleEngine = {
    version: ENGINE_VERSION,

    // 7.1 构建匿名设备注册的未压缩 JSON 对象与 cdid / openudid
    buildRegisterPayloadJson: function() {
      const now = Date.now();
      const cdid = randomUUID();
      const openudid = getRandomBytes(8).toString('hex');
      const header = {
        display_name: '红果免费短剧', update_version_code: 73932, manifest_version_code: 73932,
        app_version_minor: '7.3.9.32', aid: 8662, channel: 'update_64', package: 'com.phoenix.read',
        app_version: '7.3.9.32', version_code: 73932, sdk_version: '3.7.0-rc.34-fanqie-xiaoshuo',
        sdk_target_version: 29, git_hash: '3a88f4e', os: 'Android', os_version: '16', os_api: 36,
        device_model: '25053RT47C', device_brand: 'Redmi', device_manufacturer: 'Redmi',
        cpu_abi: 'arm64-v8a', release_build: 'b5e187f', density_dpi: 520, display_density: 'mdpi',
        resolution: '1280x2772', language: 'zh', timezone: 8, access: 'wifi', not_request_sender: 0,
        carrier: 'CHINA MOBILE', mcc_mnc: '46000', rom: 'eng.root.20231116.160340',
        rom_version: 'W528JS release-keys', cdid: cdid,
        sig_hash: '56a962410c494bbaf0b58dba20cae56f', openudid: openudid,
        clientudid: randomUUID(), ipv6_list: [], region: 'CN', tz_name: 'Asia/Shanghai',
        tz_offset: 28800, sim_region: 'cn', sim_serial_number: [], oaid_may_support: false,
        req_id: randomUUID(), device_platform: 'android',
        custom: { account_region_src: 'fallback', account_region: 'cn', host_bit: 64, dragon_device_type: 'phone' },
        pre_installed_channel: '', apk_first_install_time: now, is_system_app: 0, sdk_flavor: 'china', guest_mode: 0
      };
      return {
        cdid,
        openudid,
        now,
        jsonText: JSON.stringify({ magic_tag: 'ss_app_log', header, _gen_time: now })
      };
    },

    // 7.2 把 gzip 压缩后的设备注册包用 ttEncrypt 加密，生成请求包
    encryptRegisterRequest: function(gzipBytes, nowTs) {
      const compressed = B.from(gzipBytes);
      const random = getRandomBytes(32);
      const derived = sha512(B.concat([sha512(random), KDF_SALT]));
      const plaintext = B.concat([sha512(compressed), compressed]);
      const encrypted = aes128CbcEncryptPkcs7(plaintext, derived.subarray(0, 16), derived.subarray(16, 32));
      const packet = B.concat([B.from('746305100000', 'hex'), random, encrypted]);
      const now = nowTs || Date.now();
      return {
        url: 'https://log5-applog-lf.fqnovel.com/service/2/device_register/?tt_data=a&cronet_version=8d40f833_2026-03-03&ttnet_version=4.2.243.31-douyin&use_store_region_cookie=1',
        method: 'POST',
        headers: {
          'User-Agent': 'com.phoenix.read/72232 (Linux; U; Android 16; zh_CN; 25053RT47C; Build/BP2A.250605.031.A3)',
          'Accept': 'application/json',
          'Content-Type': 'application/octet-stream;tt-data=a',
          'log-encode-type': 'gzip',
          'x-ss-dp': '8662',
          'x-ss-req-ticket': String(now),
          'x-vc-bdturing-sdk-version': '4.0.3.cn',
          'lc': '101',
          'sdk-version': '2',
          'passport-sdk-version': '5051452',
          'x-neptune': '-8|50:51:59:30:40:47:49:39',
          'x-ss-stub': md5Upper(packet)
        },
        body_base64: packet.toString('base64')
      };
    },

    parseRegisterResponse: function(respText, cdid, openudid) {
      const data = typeof respText === 'string' ? JSON.parse(respText) : respText;
      const getStr = (n) => {
        const s = data?.[`${n}_str`];
        const v = (s === undefined || s === null || s === '') ? data?.[n] : s;
        return v != null ? String(v) : '';
      };
      const device_id = getStr('device_id');
      const iid = getStr('install_id');
      if (!device_id || device_id === '0' || !iid || iid === '0') {
        throw new Error('Invalid registration device_id/iid');
      }
      return {
        device_id,
        iid,
        cdid,
        openudid: openudid ? String(openudid) : getRandomBytes(8).toString('hex')
      };
    },

    // 7.3 生成剧集拉流请求 (支持单集或批量 vid 列表；优先 GET video_tab，备用 POST)
    buildPlayRequest: function(seriesId, vid, episodeNum, identity) {
      if (typeof identity === 'string') {
        try { identity = JSON.parse(identity); } catch (_) { identity = {}; }
      }
      identity = identity || {};
      const device = {
        ...DEVICE_BASE,
        device_id: String(identity.device_id || ''),
        iid: String(identity.iid || ''),
        cdid: String(identity.cdid || ''),
        openudid: String(identity.openudid || getRandomBytes(8).toString('hex'))
      };

      const rawVids = Array.isArray(vid)
        ? vid
        : String(vid || seriesId).split(',');
      const targetVids = rawVids.map(v => String(v || '').trim()).filter(Boolean);
      const vidCsv = targetVids.length ? targetVids.join(',') : String(seriesId);

      const VIDEO_POST_API = 'https://api5-normal-sinfonlineb.fqnovel.com/novel/player/multi_video_model/v1/';
      const VIDEO_TAB_API = 'https://api5-normal-sinfonlineb.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v1/';
      const SHORTPLAY_API = 'https://api3-normal-sinfonlinea.fqnovel.com/novel/player/video_model/v1/';

      const payload = JSON.stringify({
        biz_param: { detail_page_version: 0, device_level: 3, disable_digg_stat: false, need_all_video_definition: true, need_mp4_align: false, use_os_player: false, use_server_dns: false, video_platform: 1024 },
        mixed_video_id_map: { '1004': targetVids.length ? targetVids : [String(seriesId)] }
      });

      const signedPost = signPlaybackRequest(VIDEO_POST_API, device, payload, device);
      const tabParams = {
        ...device,
        video_id: vidCsv,
        video_id_type: '0',
        device_level: '1',
        need_all_video_definition: '1',
        need_mp4_align: '0',
        use_os_player: '0',
        video_platform: '1024',
        source: '0',
        from_video_id: ''
      };
      const signedTab = signPlaybackRequest(VIDEO_TAB_API, tabParams, null, device);

      const primaryVid = targetVids[0] || String(seriesId);
      const shortplayParams = {
        iid: device.iid,
        device_id: device.device_id,
        aid: '1967',
        app_name: 'novelapp',
        version_code: '72132',
        version_name: '7.2.1.32',
        device_platform: 'android',
        device_brand: 'Xiaomi',
        os_version: '13',
        cdid: device.cdid
      };
      const shortplayBody = JSON.stringify({
        video_id: primaryVid,
        content_type: 1004,
        biz_param: { detail_page_version: 0, device_level: 3, disable_digg_stat: false, disable_video_relate_book: false, from_video_id: '', need_all_video_definition: true, need_mp4_align: false, source: 4, use_os_player: false, use_server_dns: false, video_platform: 3 }
      });
      const spQuery = pythonUrlEncode(shortplayParams);
      const spTs = Math.floor(Date.now() / 1000);
      const spBuf = B.from(shortplayBody, 'utf8');
      const spStub = md5Upper(spBuf);
      const shortplayHeaders = {
        'User-Agent': 'com.dragon.read',
        'Content-Type': 'application/json; charset=utf-8',
        'x-ss-req-ticket': String(spTs * 1000),
        'x-khronos': String(spTs),
        'x-ladon': ladonEncryptArx(spTs, 1611921764, 1967),
        'x-argus': argusSign551(spQuery, spStub, spTs, 1967, 1611921764, device.device_id, '', Math.floor(Math.random() * 0xffffffff), '7.2.1.32'),
        'x-ss-stub': spStub
      };

      return JSON.stringify({
        preferred_method: 'post',
        url: signedPost.url,
        method: 'POST',
        headers: signedPost.headers,
        body: signedPost.body,
        tab_request: {
          url: signedTab.url,
          method: 'GET',
          headers: signedTab.headers
        },
        shortplay_request: {
          url: `${SHORTPLAY_API}?${spQuery}`,
          method: 'POST',
          headers: shortplayHeaders,
          body: shortplayBody
        }
      });
    },

    // 7.4 解析官方响应，严格过滤不兼容编码（如 bytevc2），支持 key_seed URL 解密与批量解析
    parsePlayResponse: function(responseInput, seriesId, vid, episodeNum) {
      let data;
      try {
        data = typeof responseInput === 'string' ? JSON.parse(responseInput) : responseInput;
      } catch (e) {
        return JSON.stringify({ code: -1, error: 'JSON parse error: ' + e.message });
      }
      const code = Number(data?.code ?? data?.Code ?? 0);
      if (code !== 0) {
        return JSON.stringify({ code: code || -1, error: 'Official API status ' + code });
      }

      const targetVid = String(vid || seriesId);
      const entry = data?.data?.[targetVid] || data?.data?.video_model_data?.[targetVid];
      const model = entry?.video_model || data?.data?.video_model;
      let info = null;
      if (typeof model === 'string') {
        try { info = JSON.parse(model); } catch (_) { info = null; }
      } else {
        info = model;
      }
      if (!info && data?.video_info?.data) info = data.video_info.data; // from fallback response
      if (!info && entry) info = entry;
      if (!info && data?.data && !data?.data?.video_model_data) info = data.data;

      const videoList = info?.video_list || {};
      const listArr = Array.isArray(videoList) ? videoList : Object.values(videoList);

      // 若没有直接给 video_list 且有 fallback_api，告知端侧继续二次直拉 fallback_api
      if ((!listArr || listArr.length === 0) && info?.fallback_api) {
        let fbUrl = '';
        if (typeof info.fallback_api === 'string') {
          try { fbUrl = JSON.parse(info.fallback_api).fallback_api || info.fallback_api; } catch { fbUrl = info.fallback_api; }
        } else if (Array.isArray(info.fallback_api)) {
          fbUrl = String(info.fallback_api[0] || '');
        } else if (info.fallback_api.fallback_api) {
          fbUrl = String(info.fallback_api.fallback_api);
        }
        if (fbUrl) {
          return JSON.stringify({
            code: 2,
            action: 'fetch_fallback',
            fallback_url: fbUrl,
            headers: { 'User-Agent': VIDEO_UA }
          });
        }
      }

      const COMPAT_H264 = ['h264', 'avc', 'avc1'];
      const COMPAT_HEVC = ['hevc', 'h265', 'hvc1', 'hev1', 'bytevc1'];
      const streams = {};
      const codecs = {};
      const backupUrls = {};
      let contentKey = null;
      let kid = null;
      let sawBytevc2 = false;
      let bestLabel = '';
      let bestRank = -1;

      for (const item of listArr) {
        if (!item) continue;
        const meta = item.video_meta || {};
        const codec = String(item.codec_type || meta.codec_type || '').toLowerCase().trim();
        const isH264 = COMPAT_H264.includes(codec);
        const isHevc = COMPAT_HEVC.includes(codec);
        if (!isH264 && !isHevc) {
          if (codec === 'bytevc2' || codec === 'bvc2') sawBytevc2 = true;
          continue;
        }

        const candidates = [item.main_url, item.backup_url].concat(Array.isArray(item.backup_url_list) ? item.backup_url_list : []);
        const resolvedList = [];
        for (const cand of candidates) {
          if (typeof cand !== 'string' || !cand) continue;
          let u = '';
          try {
            u = info.key_seed ? decryptSpadeUrl(cand, info.key_seed) : cleanUrl(cand);
          } catch (_) {
            u = cleanUrl(cand);
          }
          if (u && u.startsWith('http') && !resolvedList.includes(u)) {
            resolvedList.push(u);
          }
        }
        if (resolvedList.length === 0) continue;

        const spadeA = item.spade_a || item.encrypt_info?.spade_a;
        const itemKey = spadeA ? deriveContentKey(spadeA) : null;
        if (!contentKey && itemKey) {
          contentKey = itemKey;
        }
        if (!kid && item.encrypt_info?.kid) {
          kid = String(item.encrypt_info.kid).toLowerCase();
        }

        const width = Number(item.vwidth || item.width || meta.vwidth || meta.width || 0);
        const height = Number(item.vheight || item.height || meta.vheight || meta.height || 0);
        const minDim = Math.min(width, height);
        const def = String(item.definition || meta.definition || '');

        let label = '360P';
        let resRank = 1;
        if (minDim >= 1000 || def.includes('1080')) { label = '1080P'; resRank = 5; }
        else if (minDim >= 700 || def.includes('720')) { label = '720P'; resRank = 4; }
        else if (minDim >= 500 || def.includes('540')) { label = '540P'; resRank = 3; }
        else if (minDim >= 450 || def.includes('480')) { label = '480P'; resRank = 2; }

        if (!streams[label] || isH264) {
          streams[label] = resolvedList[0];
          codecs[label] = isH264 ? 'h264' : (codec === 'bytevc1' ? 'bytevc1' : codec);
          backupUrls[label] = resolvedList;
          if (!contentKey && itemKey) contentKey = itemKey;
          if (resRank > bestRank || (resRank === bestRank && isH264)) {
            bestRank = resRank;
            bestLabel = label;
          }
        }
      }

      if (Object.keys(streams).length === 0) {
        return JSON.stringify({
          code: sawBytevc2 ? -2 : -1,
          error_code: sawBytevc2 ? 'CODEC_BYTEVC2_UNSUPPORTED' : 'NO_COMPATIBLE_SOURCE',
          error: sawBytevc2
            ? '本集暂仅提供 ByteVC2 (H.266) 格式，暂无兼容 H.264/HEVC 片源'
            : '未提取到可播放的兼容片源地址',
          version: ENGINE_VERSION
        });
      }

      return JSON.stringify({
        code: 0,
        series_id: String(seriesId),
        vid: targetVid,
        episode: Number(episodeNum),
        default_quality: bestLabel || Object.keys(streams)[0],
        streams,
        codecs,
        backup_urls: backupUrls,
        content_key_hex: contentKey,
        kid,
        ttl_seconds: 7200,
        version: ENGINE_VERSION
      });
    },

    parseBatchPlayResponse: function(responseInput, seriesId, vidToEpMap) {
      let data;
      try {
        data = typeof responseInput === 'string' ? JSON.parse(responseInput) : responseInput;
      } catch (e) {
        return JSON.stringify({ code: -1, error: 'JSON parse error: ' + e.message });
      }
      const code = Number(data?.code ?? data?.Code ?? 0);
      if (code !== 0) {
        return JSON.stringify({ code: code || -1, error: 'Official API status ' + code });
      }
      const mapObj = vidToEpMap || {};
      const modelMap = data?.data?.video_model_data || data?.data || {};
      const episodes = {};
      for (const vid of Object.keys(mapObj)) {
        const epNum = Number(mapObj[vid]);
        if (!epNum || !modelMap[vid]) continue;
        const single = HongguoRuleEngine.parsePlayResponse({ code: 0, data: { [vid]: modelMap[vid] } }, seriesId, vid, epNum);
        try {
          const parsed = JSON.parse(single);
          if (parsed && parsed.code === 0 && parsed.streams && Object.keys(parsed.streams).length > 0) {
            episodes[String(epNum)] = parsed;
          }
        } catch (_) {}
      }
      return JSON.stringify({
        code: Object.keys(episodes).length > 0 ? 0 : -1,
        episodes,
        version: ENGINE_VERSION
      });
    },

    buildSearchRequest: function(keyword, identity, page) {
      const pg = Math.max(1, Math.min(50, Number(page) || 1));
      const device = {
        ...DEVICE_BASE,
        version_code: '72232',
        version_name: '7.2.2.32',
        manifest_version_code: '72232',
        update_version_code: '72232',
        pv_player: '72232',
        iid: String((identity && identity.iid) || ''),
        device_id: String((identity && identity.device_id) || ''),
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
      let requestTicket = ticketBase;
      let query = '';
      let url = '';
      for (let n = 0; n < 128; n += 1) {
        requestTicket = ticketBase + n;
        query = pythonUrlEncode({ ...base, ts: String(khronos), _rticket: String(requestTicket) });
        url = `${SEARCH_API}?${query}`;
        if (branchOf(url, null, khronos) === 0) break;
        if (n === 127) throw new Error('Failed to find valid search signature offset');
      }
      const random = Math.floor(Math.random() * 65536);
      const headers = {
        'User-Agent': SEARCH_UA,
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
      return { url, headers };
    },

    parseSearchResponse: function(responseInput, targetTitle) {
      let data;
      try {
        if (typeof responseInput === 'string') {
          const normalizedRaw = preserveLargeJsonIntegers(responseInput, [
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

  global.HongguoRuleEngine = HongguoRuleEngine;
  if (typeof module !== 'undefined' && module.exports) {
    module.exports = {
      HongguoRuleEngine,
      deriveContentKey,
      decryptSpadeUrl,
      signPlaybackRequest,
      sm3,
      sha512,
      aes128CbcEncryptPkcs7,
      aes128CbcDecryptRaw,
      VERSION: ENGINE_VERSION
    };
  }
})(typeof globalThis !== 'undefined' ? globalThis : typeof window !== 'undefined' ? window : this);
