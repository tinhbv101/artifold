// Artifold Sheet formula engine: a port of internal/live/sheet (fractional keys, id-form formulas, evaluation),
// held to the same shared cases (testdata/sheet_cases.json) as the Go engine. Loaded before sheet@1.js.
(() => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);
  const own = (o, k) => (isObj(o) && Object.hasOwn(o, k) ? o[k] : undefined);
  const strOf = (v) => (typeof v === 'string' ? v : '');

  // ---- fractional keys (fractional.go) ----
  const DIGITS = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz';
  const MIN_INT = 'A' + '0'.repeat(26), MAX_AT = 1024, REKEY_LEN = 200;
  const keyErr = () => Object.assign(new Error(loc('vị trí không hợp lệ')), { kind: 'key' });

  function intLen(h) {
    if (h >= 'a' && h <= 'z') return h.charCodeAt(0) - 97 + 2;
    if (h >= 'A' && h <= 'Z') return 90 - h.charCodeAt(0) + 2;
    return 0;
  }
  const intPart = (k) => k.slice(0, intLen(k[0]));

  function validKey(k) {
    if (typeof k !== 'string' || k === '' || k.length > MAX_AT || ![...k].every((c) => DIGITS.includes(c))) return false;
    const n = intLen(k[0]);
    if (n === 0 || n > k.length || k.slice(0, n) === MIN_INT) return false;
    return !k.slice(n).endsWith('0');
  }

  function midpoint(a, b) {
    if (b !== '') {
      let n = 0;
      while (n < b.length && (n < a.length ? a[n] : '0') === b[n]) n++;
      if (n > 0) return b.slice(0, n) + midpoint(a.slice(Math.min(n, a.length)), b.slice(n));
    }
    const da = a !== '' ? DIGITS.indexOf(a[0]) : 0, db = b !== '' ? DIGITS.indexOf(b[0]) : DIGITS.length;
    if (db - da > 1) return DIGITS[Math.floor((da + db + 1) / 2)];
    if (b.length > 1) return b.slice(0, 1);
    return DIGITS[da] + midpoint(a !== '' ? a.slice(1) : '', '');
  }

  function incInt(x) {
    let head = x[0];
    const ds = [...x.slice(1)];
    for (let i = ds.length - 1; i >= 0; i--) {
      const d = DIGITS.indexOf(ds[i]) + 1;
      if (d < DIGITS.length) {
        ds[i] = DIGITS[d];
        return head + ds.join('');
      }
      ds[i] = '0';
    }
    if (head === 'Z') return 'a0';
    if (head === 'z') return null;
    head = String.fromCharCode(head.charCodeAt(0) + 1);
    if (head > 'a') ds.push('0');
    else ds.pop();
    return head + ds.join('');
  }

  function decInt(x) {
    let head = x[0];
    const ds = [...x.slice(1)], last = DIGITS[DIGITS.length - 1];
    for (let i = ds.length - 1; i >= 0; i--) {
      const d = DIGITS.indexOf(ds[i]) - 1;
      if (d >= 0) {
        ds[i] = DIGITS[d];
        return head + ds.join('');
      }
      ds[i] = last;
    }
    if (head === 'a') return 'Z' + last;
    if (head === 'A') return null;
    head = String.fromCharCode(head.charCodeAt(0) - 1);
    if (head < 'Z') ds.push(last);
    else ds.pop();
    return head + ds.join('');
  }

  function rawKeyBetween(a, b) {
    if (a === '') {
      if (b === '') return 'a0';
      const ib = intPart(b);
      if (ib === MIN_INT) return ib + midpoint('', b.slice(ib.length));
      if (ib < b) return ib;
      return decInt(ib);
    }
    const ia = intPart(a), fa = a.slice(ia.length);
    if (b === '') return incInt(ia) ?? ia + midpoint(fa, '');
    const ib = intPart(b);
    if (ia === ib) return ia + midpoint(fa, b.slice(ib.length));
    const i = incInt(ia);
    if (i !== null && i < b) return i;
    return ia + midpoint(fa, '');
  }

  function rawNKeys(a, b, n) {
    if (n <= 0) return [];
    if (n === 1) return [rawKeyBetween(a, b)];
    const out = [];
    if (b === '') {
      for (let i = 0, k = a; i < n; i++) out.push(k = rawKeyBetween(k, ''));
      return out;
    }
    if (a === '') {
      for (let i = n - 1, k = b; i >= 0; i--) out[i] = k = rawKeyBetween('', k);
      return out;
    }
    const mid = Math.floor(n / 2), c = rawKeyBetween(a, b);
    return [...rawNKeys(a, c, mid), c, ...rawNKeys(c, b, n - mid - 1)];
  }

  function checkBounds(a, b) {
    if ((a !== '' && !validKey(a)) || (b !== '' && !validKey(b)) || (a !== '' && b !== '' && a >= b)) throw keyErr();
  }
  // Ties (a >= b) throw: re-key one of the tied rows in the same batch, then insert between.
  const keyBetween = (a, b) => (checkBounds(a, b), rawKeyBetween(a, b));
  const nKeysBetween = (a, b, n) => (checkBounds(a, b), rawNKeys(a, b, n));
  const rekey = (n) => rawNKeys('', '', n);
  const needsRekey = (k) => k.length > REKEY_LEN;

  // ---- Go-compatible text helpers ----
  const SPACE = '\\t\\n\\v\\f\\r \\u0085\\u00A0\\u1680\\u2000-\\u200A\\u2028\\u2029\\u202F\\u205F\\u3000';
  const TRIM = new RegExp(`^[${SPACE}]+|[${SPACE}]+$`, 'g');
  const goTrim = (s) => s.replace(TRIM, ''); // strings.TrimSpace: U+0085 yes, U+FEFF no
  const ASCII = /^[\x00-\x7f]*$/;
  const UPPER_FIX = new Map([[0x1FB3, 0x1FBC], [0x1FC3, 0x1FCC], [0x1FF3, 0x1FFC]]), LOWER_FIX = new Map([[0x130, 0x69]]);
  for (const b of [0x1F80, 0x1F90, 0x1FA0]) for (let i = 0; i < 8; i++) UPPER_FIX.set(b + i, b + i + 8);
  // Go maps case one code point to one (no final sigma, ß stays); JS mappings that expand keep the character.
  function mapCase(s, up) {
    if (ASCII.test(s)) return up ? s.toUpperCase() : s.toLowerCase();
    const fix = up ? UPPER_FIX : LOWER_FIX;
    let out = '';
    for (const ch of s) {
      const f = fix.get(ch.codePointAt(0));
      if (f !== undefined) {
        out += String.fromCodePoint(f);
        continue;
      }
      const m = up ? ch.toUpperCase() : ch.toLowerCase();
      out += m.length === ch.length || [...m].length === 1 ? m : ch;
    }
    return out;
  }
  const lowerCache = new Map();
  function goLower(s) {
    let v = lowerCache.get(s);
    if (v === undefined) {
      if (lowerCache.size > 20000) lowerCache.clear();
      lowerCache.set(s, v = mapCase(s, false));
    }
    return v;
  }
  const goUpper = (s) => mapCase(s, true);
  const asciiUpper = (s) => s.replace(/[a-z]+/g, (m) => m.toUpperCase());
  // Code-point order (UTF-8 byte order), not UTF-16 unit order.
  function cmpCP(a, b) {
    const n = Math.min(a.length, b.length);
    for (let i = 0; i < n; i++) {
      let x = a.charCodeAt(i), y = b.charCodeAt(i);
      if (x === y) continue;
      if (x >= 0xD800) x = x >= 0xE000 ? x - 0x800 : x + 0x2000;
      if (y >= 0xD800) y = y >= 0xE000 ? y - 0x800 : y + 0x2000;
      return x < y ? -1 : 1;
    }
    return a.length === b.length ? 0 : a.length < b.length ? -1 : 1;
  }
  const cpLen = (s) => {
    let n = 0;
    for (const _ of s) n++;
    return n;
  };
  const nfc = (s) => (typeof s === 'string' ? s.normalize('NFC') : s);

  // ---- numbers ----
  // 15 significant digits, ties away from zero, as Excel; Go's round15 corrects strconv to agree with this.
  const round15 = (x) => Number(x.toPrecision(15));
  const fbuf = new DataView(new ArrayBuffer(8));
  const bitsHi = (x) => (fbuf.setFloat64(0, x), fbuf.getUint32(0));
  function withExp(x, e) {
    fbuf.setFloat64(0, x);
    fbuf.setUint16(0, (fbuf.getUint16(0) & 0x800f) | (e << 4));
    return fbuf.getFloat64(0);
  }
  function frexp(f) {
    if (f === 0 || !Number.isFinite(f)) return [f, 0];
    let exp = 0;
    if (Math.abs(f) < 2.2250738585072014e-308) f *= 2 ** 52, exp = -52;
    exp += ((bitsHi(f) >>> 20) & 0x7ff) - 1023 + 1;
    return [withExp(f, 1022), exp];
  }
  function ldexp(frac, exp) {
    if (frac === 0 || !Number.isFinite(frac)) return frac;
    if (Math.abs(frac) < 2.2250738585072014e-308) frac *= 2 ** 52, exp -= 52;
    exp += ((bitsHi(frac) >>> 20) & 0x7ff) - 1023;
    if (exp < -1075) return frac < 0 ? -0 : 0;
    if (exp > 1023) return frac < 0 ? -Infinity : Infinity;
    let m = 1;
    if (exp < -1022) exp += 53, m = 2 ** -53;
    return m * withExp(frac, exp + 1023);
  }
  // Go's math.Pow, so integer powers (1.05^12, 10^-k) match the server bit for bit.
  function goPow(x, y) {
    if (y === 0 || x === 1) return 1;
    if (y === 1) return x;
    if (Number.isNaN(x) || Number.isNaN(y)) return NaN;
    if (x === 0) {
      const odd = Number.isInteger(y) && Math.abs(y % 2) === 1, neg = Object.is(x, -0);
      if (y < 0) return neg && odd ? -Infinity : Infinity;
      return neg && odd ? x : 0;
    }
    if (!Number.isFinite(y)) return x === -1 ? 1 : (Math.abs(x) < 1) === (y > 0) ? 0 : Infinity;
    if (!Number.isFinite(x)) {
      if (x < 0) return goPow(1 / x, -y);
      return y < 0 ? 0 : Infinity;
    }
    if (y === 0.5) return Math.sqrt(x);
    if (y === -0.5) return 1 / Math.sqrt(x);
    let yi = Math.trunc(Math.abs(y)), yf = Math.abs(y) - yi;
    if (yf !== 0 && x < 0) return NaN;
    if (yi >= 2 ** 63) return x === -1 ? 1 : (Math.abs(x) < 1) === (y > 0) ? 0 : Infinity;
    let a1 = 1, ae = 0;
    if (yf !== 0) {
      if (yf > 0.5) yf--, yi++;
      a1 = Math.exp(yf * Math.log(x)); // shortcut: Go's Exp/Log are per-arch assembly, so fractional powers may differ in the last bit
    }
    let [x1, xe] = frexp(x);
    for (let i = BigInt(yi); i !== 0n; i >>= 1n) {
      if (xe < -4096 || xe > 4096) {
        ae += xe;
        break;
      }
      if (i & 1n) a1 *= x1, ae += xe;
      x1 *= x1;
      xe *= 2;
      if (x1 < 0.5) x1 += x1, xe--;
    }
    if (y < 0) a1 = 1 / a1, ae = -ae;
    return ldexp(a1, ae);
  }

  const RE_STD = /^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$/;
  const RE_GROUP = /^[+-]?[1-9][0-9]{0,2}(\.[0-9]{3})+(,[0-9]+)?$/;
  const RE_COMMA = /^[+-]?[0-9]*,[0-9]+$/;
  // Numeric text: 12.5, 1e3, vi-VN 12,5 and 1.234.567,5, a trailing %; "1.500" is 1500 (grouping), "1.5" a decimal.
  function parseNumber(s) {
    s = goTrim(s);
    let div = 1;
    if (s.endsWith('%')) s = goTrim(s.slice(0, -1)), div = 100;
    if (RE_GROUP.test(s)) s = s.replaceAll('.', '').replaceAll(',', '.');
    else if (RE_COMMA.test(s)) s = s.replace(',', '.');
    else if (!RE_STD.test(s)) return null;
    const n = Number(s);
    return Number.isFinite(n) ? n / div : null;
  }

  // Typed cell text -> stored "in": number, bool, or the text unchanged (formulas and '-prefixed text included).
  function parseInput(typed) {
    if (typed === '' || typed[0] === '=' || typed[0] === "'") return typed;
    const up = goUpper(typed);
    if (up === 'TRUE') return true;
    if (up === 'FALSE') return false;
    const n = parseNumber(typed);
    return n === null ? typed : n;
  }

  // Number as text: 15 digits, decimal comma, no grouping, E notation from 1e15 up and below 1e-6.
  function fmtGeneral(x) {
    const r = round15(x);
    if (r === 0) return '0';
    const a = Math.abs(r);
    let s = String(r);
    if (a >= 1e15 || a < 1e-6) {
      const [m, e] = r.toExponential().split('e');
      s = m + 'E' + e[0] + e.slice(1).padStart(2, '0');
    }
    return s.replace('.', ',');
  }

  // Exact fixed-point text of |x| with d decimals, rounding exact halves to even as strconv does.
  function fixedGo(x, d) {
    x = Math.abs(x);
    fbuf.setFloat64(0, x);
    const hi = fbuf.getUint32(0), lo = fbuf.getUint32(4), be = (hi >>> 20) & 0x7ff;
    let m = (BigInt(hi & 0xfffff) << 32n) | BigInt(lo), e = be - 1075;
    if (be === 0) e = -1074;
    else m |= 1n << 52n;
    let q;
    if (e >= 0) q = (m << BigInt(e)) * 10n ** BigInt(d);
    else {
      const sh = BigInt(-e), scaled = m * 10n ** BigInt(d), half = 1n << (sh - 1n);
      q = scaled >> sh;
      const rem = scaled - (q << sh);
      if (rem > half || (rem === half && (q & 1n))) q++;
    }
    const s = q.toString().padStart(d + 1, '0');
    return d ? s.slice(0, -d) + '.' + s.slice(-d) : s;
  }

  // ---- values ----
  const EMPTY = Object.freeze({ k: 'empty' }), TRUE = Object.freeze({ k: 'bool', v: true }), FALSE = Object.freeze({ k: 'bool', v: false });
  const ERRORS = ['#DIV/0!', '#VALUE!', '#REF!', '#NAME?', '#N/A', '#NUM!', '#CYCLE!', '#SPILL!', '#CALC!'];
  const ERR = Object.fromEntries(ERRORS.map((c) => [c, Object.freeze({ k: 'err', v: c })]));
  const num = (x) => (Number.isFinite(x) ? { k: 'num', v: x } : ERR['#NUM!']);
  const str = (s) => ({ k: 'str', v: s });
  const bool = (b) => (b ? TRUE : FALSE);
  const isErr = (v) => v.k === 'err';

  // ---- lexer (formula.go) ----
  const T_EOF = 0, T_NUM = 1, T_STR = 2, T_ERR = 3, T_REF = 4, T_IDENT = 5, T_OP = 6, T_LP = 7, T_RP = 8, T_SEP = 9;
  const MAX_NESTING = 64, MAX_INPUT = 10000;
  const RE_NUM = /([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?/y;
  const RE_IDENT = /[\p{L}_][\p{L}\p{N}_.]*/uy;
  const RE_CELL = /(\$?)([A-Za-z]{1,3})(\$?)([0-9]{1,7})/y;
  const RE_COL = /(\$?)([A-Za-z]{1,3})/y;
  const RE_ROW = /(\$?)([0-9]{1,7})/y;
  const RE_AFTER = /[\p{L}\p{N}_.$(!]/uy;
  const RE_ID = /^[A-Za-z0-9_.~:@+-]{1,40}$/;
  const validID = (s) => RE_ID.test(s) && /[^.]/.test(s);
  const at = (re, s, i) => ((re.lastIndex = i), re.exec(s));

  const syntax = (msg) => Object.assign(new Error(loc('công thức không hợp lệ: ') + msg), { kind: 'syntax' });

  function lex(src, idForm) {
    const toks = [];
    let i = 1;
    for (;;) {
      while (i < src.length && ' \t\r\n'.includes(src[i])) i++;
      if (i >= src.length) {
        toks.push({ kind: T_EOF, start: i, end: i });
        return toks;
      }
      const t = lexOne(src, i, idForm);
      toks.push(t);
      i = t.end;
    }
  }

  function lexOne(src, i, idForm) {
    const c = src[i];
    if (c === '"') {
      let val = '';
      for (let j = i + 1; j < src.length; j++) {
        const q = src.indexOf('"', j);
        if (q < 0) break;
        val += src.slice(j, q);
        if (src[q + 1] !== '"') return { kind: T_STR, start: i, end: q + 1, val };
        val += '"';
        j = q + 1;
      }
      throw syntax(loc('thiếu dấu " đóng'));
    }
    if (c === '#') {
      const up = asciiUpper(src.slice(i, i + 7));
      for (const code of ERRORS) if (up.startsWith(code)) return { kind: T_ERR, start: i, end: i + code.length };
      throw syntax(loc('mã lỗi không hợp lệ'));
    }
    if (c === '{') {
      if (!idForm) throw syntax(loc('không hỗ trợ dấu {'));
      return lexIDRef(src, i);
    }
    if (c === '(') return { kind: T_LP, start: i, end: i + 1 };
    if (c === ')') return { kind: T_RP, start: i, end: i + 1 };
    if (c === ',' || c === ';') return { kind: T_SEP, start: i, end: i + 1 };
    const two = src.slice(i, i + 2);
    if (two === '<>' || two === '<=' || two === '>=') return { kind: T_OP, start: i, end: i + 2, op: two };
    if ('+-*/^&=<>%'.includes(c)) return { kind: T_OP, start: i, end: i + 1, op: c };
    if (!idForm) {
      const t = lexA1Ref(src, i);
      if (t) return t;
    }
    let m = at(RE_NUM, src, i);
    if (m) {
      const n = Number(m[0]);
      if (!Number.isFinite(n)) throw syntax(loc('số không hợp lệ'));
      return { kind: T_NUM, start: i, end: i + m[0].length, num: n };
    }
    m = at(RE_IDENT, src, i);
    if (m) return { kind: T_IDENT, start: i, end: i + m[0].length };
    throw syntax(loc(`ký tự không hợp lệ "{0}"`, String.fromCodePoint(src.codePointAt(i))));
  }

  // [$]letters[$]digits, up to 3 letters and 7 digits; null when malformed.
  function parseA1(s) {
    let i = 0, col = 0, row = 0;
    if (s[i] === '$') i++;
    let start = i;
    while (i < s.length && i - start < 4 && /[A-Za-z]/.test(s[i])) col = col * 26 + (s.charCodeAt(i++) | 0x20) - 96;
    if (i === start || i - start > 3) return null;
    if (s[i] === '$') i++;
    start = i;
    while (i < s.length && s[i] >= '0' && s[i] <= '9') row = row * 10 + s.charCodeAt(i++) - 48;
    if (i !== s.length || i === start || i - start > 7 || row === 0) return null;
    return { col, row };
  }

  function colName(n) {
    let s = '';
    for (; n > 0; n = Math.floor((n - 1) / 26)) s = String.fromCharCode(65 + ((n - 1) % 26)) + s;
    return s;
  }

  const cellEnd = (m) => {
    const p = parseA1(m[2] + m[4]);
    return { colN: p ? p.col : 0, rowN: p ? p.row : 0, hasR: true, hasC: true, absC: m[1] === '$', absR: m[3] === '$' };
  };
  const lineEnd = (m, isCol) => (isCol
    ? { colN: parseA1(m[2] + '1').col, hasC: true, absC: m[1] === '$' }
    : { rowN: Number(m[2]), hasR: true, absR: m[1] === '$' });

  // An optional sheet prefix and a cell, cell range, column range or row range; null when there is none.
  function lexA1Ref(src, i) {
    let j = i;
    const ref = { isRange: false, sheet: '', hasTab: false, body: i };
    if (src[j] === "'") {
      let name = '', k = j + 1;
      for (; k < src.length; k++) { // "''" inside quotes is one "'"
        if (src[k] === "'") {
          if (k + 1 >= src.length || src[k + 1] !== "'") break;
          k++;
        }
        name += src[k];
      }
      if (!name || k + 1 >= src.length || src[k + 1] !== '!') throw syntax(loc('tên trang tính không hợp lệ'));
      ref.sheet = name, ref.hasTab = true, j = k + 2;
    } else {
      const m = at(RE_IDENT, src, j);
      if (m && j + m[0].length < src.length && src[j + m[0].length] === '!') ref.sheet = m[0], ref.hasTab = true, j += m[0].length + 1;
    }
    ref.body = j;
    const end = a1Ends(src, j, ref);
    if (end < 0) {
      if (ref.hasTab) throw syntax(loc('địa chỉ sau tên trang tính không hợp lệ'));
      return null;
    }
    return { kind: T_REF, start: i, end, ref };
  }

  function a1Ends(src, j, ref) {
    const bounded = (end) => !at(RE_AFTER, src, end);
    const m = at(RE_CELL, src, j);
    if (m) {
      const end = j + m[0].length;
      ref.a = cellEnd(m);
      if (src[end] === ':') {
        const m2 = at(RE_CELL, src, end + 1);
        if (m2 && bounded(end + 1 + m2[0].length)) {
          ref.b = cellEnd(m2), ref.isRange = true;
          return end + 1 + m2[0].length;
        }
      }
      return bounded(end) ? end : -1;
    }
    for (const [re, isCol] of [[RE_COL, true], [RE_ROW, false]]) {
      const m1 = at(re, src, j);
      if (!m1) continue;
      const colon = j + m1[0].length;
      if (src[colon] !== ':') continue;
      const m2 = at(re, src, colon + 1);
      if (!m2 || !bounded(colon + 1 + m2[0].length)) continue;
      ref.a = lineEnd(m1, isCol), ref.b = lineEnd(m2, isCol), ref.isRange = true;
      return colon + 1 + m2[0].length;
    }
    return -1;
  }

  // "{…}" or "{…}:{…}" at i.
  function lexIDRef(src, i) {
    const [a, end1] = idEnd(src, i);
    const ref = { a, sheet: a.tab, hasTab: a.hasTab, isRange: false };
    let end = end1;
    if (end + 1 < src.length && src[end] === ':' && src[end + 1] === '{') {
      const [b, end2] = idEnd(src, end + 1);
      if (a.hasR !== b.hasR || a.hasC !== b.hasC || a.hasTab !== b.hasTab || a.tab !== b.tab) throw syntax(loc('hai đầu vùng không khớp'));
      ref.b = b, ref.isRange = true, end = end2;
    } else if (!a.hasR || !a.hasC) throw syntax(loc('tham chiếu thiếu dòng hoặc cột'));
    return { kind: T_REF, start: i, end, ref };
  }

  function idEnd(src, i) {
    const k = src.indexOf('}', i);
    if (k < 0) throw syntax(loc('thiếu dấu }'));
    const e = { row: '', col: '', tab: '', hasR: false, hasC: false, absR: false, absC: false, hasTab: false };
    const seen = new Set();
    for (const part of src.slice(i + 1, k).split(',')) {
      const key = part.length > 2 && part[1] === ':' ? part.slice(0, 2) : part;
      if (seen.has(key)) throw syntax(loc(`tham chiếu lặp "{0}"`, key));
      seen.add(key);
      const id = part.slice(Math.min(2, part.length));
      if (key === '$r') e.absR = true;
      else if (key === '$c') e.absC = true;
      else if (key === 't:' || key === 'r:' || key === 'c:') {
        if (!validID(id)) throw syntax(loc(`mã không hợp lệ "{0}"`, id));
        if (key[0] === 't') e.tab = id, e.hasTab = true;
        else if (key[0] === 'r') e.row = id, e.hasR = true;
        else e.col = id, e.hasC = true;
      } else throw syntax(loc(`phần tham chiếu không hợp lệ "{0}"`, part));
    }
    if (!e.hasR && !e.hasC) throw syntax(loc('tham chiếu rỗng'));
    return [e, k + 1];
  }

  // ---- parser ----
  // Nodes: binary chains are n-ary and unary signs are counted, so long "1+1+…" or "------1" never nest deeply.
  const N_NUM = 1, N_STR = 2, N_BOOL = 3, N_ERR = 4, N_REF = 5, N_NAME = 6, N_CALL = 7, N_BIN = 8, N_UN = 9, N_PCT = 10, N_MISSING = 11;
  const LEVELS = [['=', '<>', '<', '<=', '>', '>='], ['&'], ['+', '-'], ['*', '/'], ['^']];

  function parse(src, idForm) {
    const toks = lex(src, idForm);
    let i = 0, depth = 0;
    const peek = () => toks[i];
    const isOp = (ops) => {
      const t = toks[i];
      if (t.kind === T_OP && ops.includes(t.op)) {
        i++;
        return t.op;
      }
      return null;
    };
    const enter = () => {
      if (++depth > MAX_NESTING) throw syntax(loc(`lồng quá {0} tầng`, MAX_NESTING));
    };
    function level(n) {
      if (n === LEVELS.length) return postfix();
      const first = level(n + 1);
      let node = null, op;
      while ((op = isOp(LEVELS[n])) !== null) {
        const right = level(n + 1);
        if (!node) node = { t: N_BIN, ops: [], args: [first] };
        node.ops.push(op);
        node.args.push(right);
      }
      return node || first;
    }
    function postfix() {
      let n = unary(), p = 0;
      while (isOp(['%'])) p++;
      return p ? { t: N_PCT, arg: n, p } : n;
    }
    function unary() {
      let signs = 0, minus = 0, op;
      while ((op = isOp(['-', '+'])) !== null) signs++, minus += op === '-' ? 1 : 0;
      const n = primary();
      return signs ? { t: N_UN, arg: n, minus } : n;
    }
    function primary() {
      const t = toks[i++];
      switch (t.kind) {
        case T_NUM: return { t: N_NUM, v: t.num };
        case T_STR: return { t: N_STR, v: t.val };
        case T_ERR: return { t: N_ERR, v: asciiUpper(src.slice(t.start, t.end)) };
        case T_REF: return { t: N_REF, ref: t.ref, res: null };
        case T_LP: {
          enter();
          const n = level(0);
          if (peek().kind !== T_RP) throw syntax(loc('thiếu dấu )'));
          i++;
          depth--;
          return n;
        }
        case T_IDENT: {
          const name = goUpper(src.slice(t.start, t.end));
          if (peek().kind === T_LP) {
            i++;
            return call(name);
          }
          if (name === 'TRUE' || name === 'FALSE') return { t: N_BOOL, v: name === 'TRUE' };
          return { t: N_NAME, v: name };
        }
      }
      throw syntax(loc('thiếu giá trị'));
    }
    function call(name) {
      enter();
      const n = { t: N_CALL, name, args: [] };
      if (peek().kind === T_RP) {
        i++;
        depth--;
        return n;
      }
      for (;;) {
        const k = peek().kind;
        n.args.push(k === T_SEP || k === T_RP ? { t: N_MISSING } : level(0));
        const nk = peek().kind;
        if (nk === T_SEP) i++;
        else if (nk === T_RP) {
          i++;
          depth--;
          return n;
        } else throw syntax(loc('thiếu dấu ) sau đối số'));
      }
    }
    const node = level(0);
    if (peek().kind !== T_EOF) throw syntax(loc(`thừa "{0}"`, src.slice(peek().start, peek().end)));
    return { node, toks };
  }

  // ---- grid (model.go) ----
  const RESERVED = new Set(['tab', 'at', 'h', 'gone']);
  const byAtId = (x, y) => (x.at < y.at ? -1 : x.at > y.at ? 1 : x.id < y.id ? -1 : x.id > y.id ? 1 : 0);

  function newAxis(es) {
    es.sort(byAtId);
    const a = { ids: es.map((e) => e.id), ats: es.map((e) => e.at), rank: new Map() };
    es.forEach((e, i) => a.rank.set(e.id, i + 1));
    return a;
  }

  // Records ([{coll, id, data, deleted}]) or a live state ({coll: {id: data}}) -> state.
  function stateOf(src) {
    if (!Array.isArray(src)) return src;
    const st = Object.create(null);
    for (const r of src) {
      if (r.deleted) continue;
      (st[r.coll] ??= Object.create(null))[r.id] = r.data;
    }
    return st;
  }

  // A read-only view: tab order and row/column ranks, gone records excluded.
  function loadGrid(src) {
    const st = stateOf(src);
    const g = { tabs: [], rows: new Map(), cols: new Map(), rowData: new Map(), goneRows: new Map(), goneCols: new Map(), tz: '', names: new Map() };
    const meta = own(own(st, 'meta'), 'sheet');
    const order = Array.isArray(own(meta, 'tabs')) ? meta.tabs.filter((t) => typeof t === 'string') : [];
    g.tz = strOf(own(meta, 'tz'));
    const tabs = new Map();
    for (const [id, d] of Object.entries(own(st, 'tabs') || {})) {
      if (own(d, 'gone') !== 1) tabs.set(id, { id, name: strOf(own(d, 'name')), frozen: own(d, 'frozen') === 1 });
    }
    const ents = { rows: new Map(), cols: new Map() }, gone = { rows: g.goneRows, cols: g.goneCols };
    for (const coll of ['rows', 'cols']) {
      for (const [id, d] of Object.entries(own(st, coll) || {})) {
        const e = { id, at: strOf(own(d, 'at')), tab: strOf(own(d, 'tab')) };
        if (own(d, 'gone') === 1) {
          gone[coll].set(id, e);
          continue;
        }
        if (!ents[coll].has(e.tab)) ents[coll].set(e.tab, []);
        ents[coll].get(e.tab).push(e);
        if (coll === 'rows') g.rowData.set(id, d);
      }
    }
    addNames(g, own(st, 'names'));
    const listed = new Set();
    for (const id of order) {
      if (tabs.has(id) && !listed.has(id)) g.tabs.push(tabs.get(id)), listed.add(id);
    }
    // Tabs missing from meta.tabs (a concurrent add) go last, by id.
    for (const id of [...tabs.keys()].sort()) if (!listed.has(id)) g.tabs.push(tabs.get(id));
    for (const t of g.tabs) {
      g.rows.set(t.id, newAxis(ents.rows.get(t.id) || []));
      g.cols.set(t.id, newAxis(ents.cols.get(t.id) || []));
    }
    return Object.assign(g, gridMethods);
  }

  function addNames(g, coll) {
    const ids = new Map();
    for (const [id, d] of Object.entries(coll || {})) {
      if (!isObj(d) || own(d, 'gone') === 1) continue;
      const key = goUpper(strOf(own(d, 'name')));
      let toks;
      try {
        toks = lex('=' + strOf(own(d, 'range')), true);
      } catch (_) {
        continue;
      }
      if (toks.length !== 2 || toks[0].kind !== T_REF || toks[0].ref.hasTab) continue;
      if (ids.has(key) && cmpCP(ids.get(key), id) < 0) continue;
      ids.set(key, id);
      g.names.set(key, { ...toks[0].ref, sheet: strOf(own(d, 'tab')), hasTab: true });
    }
  }

  const gridMethods = {
    tabByName(name) {
      const k = goLower(name);
      return this.tabs.find((t) => goLower(t.name) === k) || null;
    },
    extent(tab) {
      const r = this.rows.get(tab);
      return r ? [r.ids.length, this.cols.get(tab).ids.length] : [0, 0];
    },
    rowId(tab, n) { return axisAt(this.rows.get(tab), n); },
    colId(tab, n) { return axisAt(this.cols.get(tab), n); },
    a1(tab, rowId, colId) {
      const r = this.rows.get(tab), c = this.cols.get(tab);
      if (!r || !r.rank.get(rowId) || !c.rank.get(colId)) return '';
      return colName(c.rank.get(colId)) + r.rank.get(rowId);
    },
    // A single-cell address to ids; throws, with kind 'outside' beyond the extent.
    parse(tab, a1) {
      const p = parseA1(a1);
      if (!p) throw new Error(loc(`địa chỉ ô "{0}" không hợp lệ`, a1));
      if (!this.rows.has(tab)) throw new Error(loc('không có trang tính này'));
      const row = this.rowId(tab, p.row), col = this.colId(tab, p.col);
      if (row === null || col === null) throw Object.assign(new Error(loc('ô nằm ngoài phạm vi trang tính: ') + a1), { kind: 'outside' });
      return { row, col };
    },
  };
  const axisAt = (a, n) => (a && n >= 1 && n <= a.ids.length ? a.ids[n - 1] : null);

  // Ranks of the surviving entries between the positions of id1 and id2, inclusive; null when an end is unknown.
  function axisSpan(a, gone, tab, id1, id2) {
    const pos = (id) => {
      const n = a.rank.get(id);
      if (n) return { id, at: a.ats[n - 1] };
      const e = gone.get(id);
      return e && e.tab === tab ? e : null;
    };
    let p = pos(id1), q = pos(id2);
    if (!p || !q) return null;
    const swapped = byAtId(q, p) < 0;
    if (swapped) [p, q] = [q, p];
    const ent = (i) => ({ id: a.ids[i], at: a.ats[i] });
    let lo = 0, hi = a.ids.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (byAtId(ent(mid), p) < 0) lo = mid + 1;
      else hi = mid;
    }
    let l2 = 0, h2 = a.ids.length;
    while (l2 < h2) {
      const mid = (l2 + h2) >> 1;
      if (byAtId(q, ent(mid)) < 0) h2 = mid;
      else l2 = mid + 1;
    }
    return { lo: lo + 1, hi: l2, swapped, ok: lo <= l2 - 1 };
  }

  // A reference to 1-based ranks; a range end on a gone row or column shrinks to the nearest survivor inside.
  function resolve(g, home, r) {
    const s = { tab: r.hasTab ? r.sheet : home, r0: 0, r1: 0, c0: 0, c1: 0, rowSwap: false, colSwap: false, ok: false };
    const rows = g.rows.get(s.tab), cols = g.cols.get(s.tab);
    if (!rows) return s;
    if (!r.isRange) {
      s.r0 = s.r1 = rows.rank.get(r.a.row) || 0;
      s.c0 = s.c1 = cols.rank.get(r.a.col) || 0;
      s.ok = s.r0 > 0 && s.c0 > 0;
      return s;
    }
    if (r.a.hasR) {
      const sp = axisSpan(rows, g.goneRows, s.tab, r.a.row, r.b.row);
      if (!sp || !sp.ok) return s;
      s.r0 = sp.lo, s.r1 = sp.hi, s.rowSwap = sp.swapped;
    } else s.r0 = 1, s.r1 = rows.ids.length;
    if (r.a.hasC) {
      const sp = axisSpan(cols, g.goneCols, s.tab, r.a.col, r.b.col);
      if (!sp) return s;
      s.c0 = sp.lo, s.c1 = sp.hi, s.colSwap = sp.swapped;
      if (!sp.ok) return s;
    } else s.c0 = 1, s.c1 = cols.ids.length;
    s.ok = s.r0 <= s.r1 && s.c0 <= s.c1;
    return s;
  }

  // ---- A1 <-> id form ----
  const outsideErr = (need) => Object.assign(
    new Error(need.map((e) => loc(`ô nằm ngoài phạm vi trang tính: trang tính "{0}" cần {1} dòng, {2} cột`, e.name, e.rows, e.cols)).join('\n')),
    { kind: 'outside', need });

  // A typed formula to its stored id form; other input is returned as is. Throws an Error with kind
  // syntax | unknown_tab (name) | outside (need: [{tab, name, rows, cols}] per tab, in tab order) | too_long.
  function toIdForm(g, tab, a1) {
    if (typeof a1 !== 'string' || !a1.startsWith('=')) return a1;
    const { toks } = parse(a1, false), need = new Map();
    let out = '', prev = 0;
    for (const t of toks) {
      out += a1.slice(prev, t.start);
      prev = t.end;
      if (t.kind === T_REF) out += idRef(g, tab, t.ref, need);
      else if (t.kind === T_SEP) out += ',';
      else out += a1.slice(t.start, t.end);
    }
    const outside = g.tabs.filter((t) => need.has(t.id)).map((t) => need.get(t.id));
    if (outside.length) throw outsideErr(outside);
    if (cpLen(out) > MAX_INPUT) throw Object.assign(new Error(loc(`công thức quá dài (tối đa {0} ký tự khi lưu)`, MAX_INPUT)), { kind: 'too_long' });
    return out;
  }

  function idRef(g, home, r, need) {
    let tab = home, tabPart = '';
    if (r.hasTab) {
      const t = g.tabByName(r.sheet);
      if (!t) throw Object.assign(new Error(loc(`không có trang tính "{0}"`, r.sheet)), { kind: 'unknown_tab', name: r.sheet });
      tab = t.id, tabPart = 't:' + t.id;
    }
    const name = g.tabs.find((t) => t.id === tab)?.name ?? '';
    const grow = (rows, cols) => {
      let e = need.get(tab);
      if (!e) {
        const [n, c] = g.extent(tab);
        need.set(tab, e = { tab, name, rows: n, cols: c });
      }
      e.rows = Math.max(e.rows, rows), e.cols = Math.max(e.cols, cols);
    };
    const end = (e) => {
      const parts = tabPart ? [tabPart] : [];
      if (e.hasR) {
        const id = g.rowId(tab, e.rowN);
        if (id === null) grow(e.rowN, 0);
        parts.push('r:' + (id ?? ''));
      }
      if (e.hasC) {
        const id = g.colId(tab, e.colN);
        if (id === null) grow(0, e.colN);
        parts.push('c:' + (id ?? ''));
      }
      if (e.hasR && e.absR) parts.push('$r');
      if (e.hasC && e.absC) parts.push('$c');
      return '{' + parts.join(',') + '}';
    };
    return r.isRange ? end(r.a) + ':' + end(r.b) : end(r.a);
  }

  // A stored formula with A1 addresses; references to gone rows, columns or tabs show #REF!.
  function toA1Form(g, tab, id) {
    if (typeof id !== 'string' || !id.startsWith('=')) return id;
    let toks;
    try {
      toks = lex(id, true);
    } catch (_) {
      return id;
    }
    let out = '', prev = 0;
    for (const t of toks) {
      out += id.slice(prev, t.start);
      prev = t.end;
      out += t.kind === T_REF ? a1Ref(g, tab, t.ref) : id.slice(t.start, t.end);
    }
    return out;
  }

  function a1Ref(g, home, r) {
    const s = resolve(g, home, r);
    if (!s.ok) return '#REF!';
    let prefix = '';
    if (r.hasTab) for (const t of g.tabs) if (t.id === s.tab) prefix = "'" + t.name.replaceAll("'", "''") + "'!";
    const end = (e, row, col) => (e.hasC ? (e.absC ? '$' : '') + colName(col) : '') + (e.hasR ? (e.absR ? '$' : '') + row : '');
    if (!r.isRange) return prefix + end(r.a, s.r0, s.c0);
    // Ranks are normalized low..high; each $ flag stays with its end; an axis with equal ends follows the other's swap.
    const lo = { ...r.a }, hi = { ...r.b };
    let rs = s.rowSwap, cs = s.colSwap;
    if (!r.a.hasR || r.a.row === r.b.row) rs = cs;
    if (!r.a.hasC || r.a.col === r.b.col) cs = rs;
    if (rs) [lo.absR, hi.absR] = [hi.absR, lo.absR];
    if (cs) [lo.absC, hi.absC] = [hi.absC, lo.absC];
    return prefix + end(lo, s.r0, s.c0) + ':' + end(hi, s.r1, s.c1);
  }

  // Typed cell text to the stored "in" (NFC first); formulas go to id form and may throw as toIdForm does.
  function cellInput(g, tab, typed) {
    const v = parseInput(nfc(String(typed)));
    return typeof v === 'string' && v.startsWith('=') ? toIdForm(g, tab, v) : v;
  }

  // ---- evaluation (eval.go) ----
  const DEFAULT_TZ = 'Asia/Ho_Chi_Minh';
  const dtf = new Map();
  function zoneFormat(tz) {
    for (const z of [tz, DEFAULT_TZ]) {
      if (!z || z === 'Local') continue;
      if (dtf.has(z)) return dtf.get(z);
      try {
        const f = new Intl.DateTimeFormat('en-US', { timeZone: z, year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric', hourCycle: 'h23' });
        dtf.set(z, f);
        return f;
      } catch (_) { /* unknown zone: fall back */ }
    }
    return null;
  }
  // Calendar parts of now in tz (meta.tz, default Asia/Ho_Chi_Minh).
  function clock(now, tz) {
    const p = {};
    for (const x of zoneFormat(tz).formatToParts(now)) p[x.type] = Number(x.value);
    return { y: p.year, mo: p.month, d: p.day, h: p.hour, mi: p.minute, s: p.second, ms: now.getUTCMilliseconds() };
  }

  const UNIX_EPOCH_SERIAL = 25569, MAX_SERIAL = 2958466;
  // Excel 1900 serial of a calendar date (Excel's fake 1900-02-29 included); month and day overflow normalize.
  function serialYMD(y, mo, d) {
    const t = new Date(0);
    t.setUTCFullYear(y, mo - 1, d);
    let s = Math.round(t.getTime() / 864e5) + UNIX_EPOCH_SERIAL;
    if (s < 61) s--; // before 1900-03-01 Excel counts from 1899-12-31
    return s;
  }
  // A serial read as Excel does, rounded to the second; null outside 0..9999-12-31.
  function dateAt(serial) {
    if (!(serial >= 0 && serial < MAX_SERIAL)) return null;
    let days = Math.floor(serial), secs = Math.round((serial - days) * 86400);
    if (secs === 86400) days++, secs = 0;
    const st = { h: Math.floor(secs / 3600), mi: Math.floor(secs / 60) % 60, s: secs % 60 };
    if (days === 0) return { ...st, y: 1900, mo: 1, d: 0 };
    if (days === 60) return { ...st, y: 1900, mo: 2, d: 29 };
    if (days < 60) days++;
    const t = new Date((days - UNIX_EPOCH_SERIAL) * 864e5);
    return { ...st, y: t.getUTCFullYear(), mo: t.getUTCMonth() + 1, d: t.getUTCDate() };
  }

  const cellKey = (tab, row, col) => tab + ' ' + row + ' ' + col;

  function toNum(v) {
    switch (v.k) {
      case 'num': return v.v;
      case 'bool': return v.v ? 1 : 0;
      case 'str': {
        const n = parseNumber(v.v);
        return n === null ? ERR['#VALUE!'] : n;
      }
      case 'err': return v;
    }
    return 0;
  }
  function toBool(v) {
    switch (v.k) {
      case 'bool': return v.v;
      case 'num': return v.v !== 0;
      case 'str': return ERR['#VALUE!'];
      case 'err': return v;
    }
    return false;
  }
  function toStr(v) {
    switch (v.k) {
      case 'str': return v.v;
      case 'num': return fmtGeneral(v.v);
      case 'bool': return v.v ? 'TRUE' : 'FALSE';
    }
    return '';
  }
  const KIND_RANK = { num: 0, str: 1, bool: 2 };
  // number < text < boolean; empty takes the other side's type; text ignores case and compares by code point.
  function compare(a, b) {
    if (a.k === 'empty' && b.k === 'empty') return 0;
    const ka = a.k === 'empty' ? b.k : a.k, kb = b.k === 'empty' ? a.k : b.k;
    if (ka !== kb) return KIND_RANK[ka] - KIND_RANK[kb];
    if (ka === 'num') {
      const x = a.k === 'empty' ? 0 : round15(a.v), y = b.k === 'empty' ? 0 : round15(b.v);
      return x < y ? -1 : x > y ? 1 : 0;
    }
    if (ka === 'str') return cmpCP(goLower(a.k === 'empty' ? '' : a.v), goLower(b.k === 'empty' ? '' : b.v));
    return (a.k === 'empty' ? 0 : +a.v) - (b.k === 'empty' ? 0 : +b.v);
  }

  const MAX_TEXT = 32767; // Excel's cell text limit; a longer built string is #VALUE!, as in Go

  // joinText concatenates within MAX_TEXT code points, checked before allocating.
  function joinText(parts) {
    let units = 0;
    for (const p of parts) units += p.length;
    let n = 0; // code units >= code points, so short results skip the count
    if (units > MAX_TEXT) for (const p of parts) if ((n += cpLen(p)) > MAX_TEXT) return ERR['#VALUE!'];
    return str(parts.join(''));
  }

  // The left operand is coerced first, so its error wins.
  function binary(op, l, r) {
    if (op === '&') {
      if (isErr(l)) return l;
      if (isErr(r)) return r;
      return joinText([toStr(l), toStr(r)]);
    }
    if (op === '=' || op === '<>' || op === '<' || op === '<=' || op === '>' || op === '>=') {
      if (isErr(l)) return l;
      if (isErr(r)) return r;
      const c = compare(l, r);
      return bool(op === '=' ? c === 0 : op === '<>' ? c !== 0 : op === '<' ? c < 0 : op === '<=' ? c <= 0 : op === '>' ? c > 0 : c >= 0);
    }
    const x = toNum(l);
    if (typeof x !== 'number') return x;
    const y = toNum(r);
    if (typeof y !== 'number') return y;
    switch (op) {
      case '+': return num(x + y);
      case '-': return num(x - y);
      case '*': return num(x * y);
      case '/': return y === 0 ? ERR['#DIV/0!'] : num(x / y);
    }
    if (x === 0 && y === 0) return ERR['#NUM!'];
    if (x === 0 && y < 0) return ERR['#DIV/0!'];
    return num(goPow(x, y));
  }

  // One evaluation of a sheet: cells by rank per tab, formulas bound to ranks, values in a Map by cellKey.
  class Engine {
    constructor(g, now, tz) {
      this.g = g;
      this.now = now;
      this.tz = tz;
      this.sheets = new Map();
      this.values = new Map();
      this.idx = 0;
      this.stack = [];
    }

    build() {
      for (const t of this.g.tabs) {
        const rows = this.g.rows.get(t.id), cols = this.g.cols.get(t.id);
        const sc = { id: t.id, rowIds: rows.ids, colIds: cols.ids, colRank: cols.rank, cells: new Array(rows.ids.length), formulas: new Set(), anchors: [], single: null, ranges: null };
        this.sheets.set(t.id, sc);
      }
      for (const sc of this.sheets.values()) {
        sc.rowIds.forEach((rid, i) => {
          const d = this.g.rowData.get(rid);
          for (const k in d) {
            if (!Object.hasOwn(d, k) || RESERVED.has(k)) continue;
            const j = sc.colRank.get(k);
            if (!j) continue;
            const v = own(d[k], 'in');
            if (v !== undefined && v !== null) this.place(sc, i, j - 1, v);
          }
        });
      }
    }

    // Creates the cell for an input: a literal, or a parsed and bound formula.
    place(sc, r, c, input) {
      const cell = { in: input, f: null, val: EMPTY, state: 2, r, c, sc, refs: [], index: 0, low: 0, onStack: false, self: false, mark: 0, volatile: false };
      (sc.cells[r] ??= new Array(sc.colIds.length))[c] = cell;
      if (typeof input === 'number') cell.val = num(input);
      else if (typeof input === 'boolean') cell.val = bool(input);
      else if (typeof input === 'string') {
        if (input === '') cell.val = EMPTY;
        else if (input[0] === "'") cell.val = str(input.slice(1));
        else if (input[0] === '=') {
          try {
            cell.f = parse(input, true).node;
            this.bind(cell, cell.f);
            this.collect(cell, cell.f);
            cell.state = 0;
            sc.formulas.add(cell);
            if (isArrayRoot(cell.f)) cell.anchor = true, sc.anchors.push(cell);
          } catch (_) {
            cell.f = null;
            cell.val = ERR['#NAME?'];
          }
        } else cell.val = str(input);
      }
      return cell;
    }

    // Resolves every reference once; SUMIF's sum_range is widened to range's shape so the cycle check sees it.
    bind(cell, n) {
      if (n.t === N_NAME && this.g.names?.has(n.v)) Object.assign(n, { t: N_REF, ref: this.g.names.get(n.v), res: null });
      if (n.t === N_REF) {
        const s = resolve(this.g, cell.sc.id, n.ref);
        n.res = { sc: this.sheets.get(s.tab), r0: s.r0 - 1, r1: s.r1 - 1, c0: s.c0 - 1, c1: s.c1 - 1, ok: s.ok };
        return;
      }
      if (n.t === N_UN || n.t === N_PCT) return this.bind(cell, n.arg);
      if (n.t !== N_BIN && n.t !== N_CALL) return;
      for (const a of n.args) this.bind(cell, a);
      if (n.t === N_CALL && (n.name === 'TODAY' || n.name === 'NOW')) cell.volatile = true;
      if (n.t === N_CALL && n.name === 'SUMIF' && n.args.length === 3 && n.args[0].t === N_REF && n.args[2].t === N_REF) {
        const rr = n.args[0].res, sr = n.args[2].res;
        if (rr.ok && sr.ok) n.args[2].res = { ...sr, r1: sr.r0 + rr.r1 - rr.r0, c1: sr.c0 + rr.c1 - rr.c0 };
      }
    }
    collect(cell, n) {
      if (n.t === N_REF) {
        if (n.res.ok) cell.refs.push(n.res);
      } else if (n.t === N_UN || n.t === N_PCT) this.collect(cell, n.arg);
      else if (n.t === N_BIN || n.t === N_CALL) for (const a of n.args) this.collect(cell, a);
    }

    // Next formula cell (in scope) inside the frame's references; walks the area or the tab's formulas, whichever is smaller.
    next(fr, inScope) {
      const refs = fr.v.refs;
      while (fr.ri < refs.length) {
        const rr = refs[fr.ri], sc = rr.sc;
        if (fr.mode === 0) {
          fr.mode = (rr.r1 - rr.r0 + 1) * (rr.c1 - rr.c0 + 1) <= sc.formulas.size ? 1 : 2;
          fr.r = rr.r0, fr.c = rr.c0, fr.it = fr.mode === 2 ? sc.formulas.values() : null;
        }
        if (fr.mode === 1) {
          while (fr.r <= rr.r1) {
            const row = sc.cells[fr.r];
            if (row) {
              while (fr.c <= rr.c1) {
                const d = row[fr.c++];
                if (d !== undefined && d.f && inScope(d)) return d;
              }
            }
            fr.r++, fr.c = rr.c0;
          }
        } else {
          for (let x = fr.it.next(); !x.done; x = fr.it.next()) {
            const d = x.value;
            if (d.r >= rr.r0 && d.r <= rr.r1 && d.c >= rr.c0 && d.c <= rr.c1 && inScope(d)) return d;
          }
        }
        fr.ri++, fr.mode = 0;
      }
      return null;
    }

    // Iterative Tarjan: a component is complete when popped, after every component it references,
    // so it is evaluated right then; components of size > 1 or with a self-reference are #CYCLE!.
    strong(root, inScope) {
      const call = [];
      const push = (v) => {
        v.index = v.low = ++this.idx;
        v.onStack = true;
        this.stack.push(v);
        call.push({ v, ri: 0, mode: 0, r: 0, c: 0, it: null });
      };
      push(root);
      while (call.length) {
        const fr = call[call.length - 1], v = fr.v, w = this.next(fr, inScope);
        if (w) {
          if (w === v) v.self = true;
          if (w.index === 0) push(w);
          else if (w.onStack) v.low = Math.min(v.low, w.index);
          continue;
        }
        call.pop();
        if (call.length) {
          const p = call[call.length - 1].v;
          p.low = Math.min(p.low, v.low);
        }
        if (v.low !== v.index) continue;
        let i = this.stack.length - 1;
        while (this.stack[i] !== v) i--;
        const comp = this.stack.splice(i);
        const cyclic = comp.length > 1 || v.self;
        for (const c of comp) {
          c.onStack = false;
          if (cyclic) this.setVal(c, ERR['#CYCLE!']);
          else if (c.state !== 2) this.compute(c);
        }
      }
    }

    run(cells, inScope = () => true) {
      for (const c of cells) {
        c.index = 0, c.low = 0, c.onStack = false, c.self = false, c.state = 0;
      }
      for (const c of cells) if (c.index === 0) this.strong(c, inScope);
    }

    setVal(c, v) {
      c.val = v, c.state = 2;
      this.values.set(cellKey(c.sc.id, c.sc.rowIds[c.r], c.sc.colIds[c.c]), v);
    }
    compute(c) {
      c.state = 1;
      const v = c.anchor ? this.anchorValue(c) : this.eval(c.f);
      this.setVal(c, v.k === 'empty' ? num(0) : v);
    }

    evalAll() {
      this.build();
      for (const sc of this.sheets.values()) {
        sc.anchors.sort((a, b) => a.r - b.r || a.c - b.c);
        for (const f of sc.formulas) anchorEdges(f);
        sc.cells.forEach((row, r) => row?.forEach((c) => {
          if (c && !c.f) this.setVal(c, c.val);
        }));
      }
      this.run([...this.sheets.values()].flatMap((sc) => [...sc.formulas]));
      for (const t of this.g.tabs) this.spills(this.sheets.get(t.id));
      return this.values;
    }
    get hasAnchors() {
      for (const sc of this.sheets.values()) if (sc.anchors.length) return true;
      return false;
    }

    anchorValue(c) {
      const a = this.callArray(c.f);
      if (a.k) return a;
      const sc = c.sc;
      if (c.r + a.rows > sc.rowIds.length || c.c + a.cols > sc.colIds.length) return ERR['#SPILL!'];
      for (let r = c.r; r < c.r + a.rows; r++) {
        for (let k = c.c; k < c.c + a.cols; k++) {
          const d = sc.cells[r]?.[k];
          if (d && d !== c && (d.f || d.val.k !== 'empty')) return ERR['#SPILL!'];
        }
      }
      c.spill = a;
      return a.v[0];
    }
    spillAt(sc, r, c) {
      for (const a of sc.anchors) {
        if (a.r > r) break;
        if (a.c > c || a.state === 1) continue;
        if (a.state !== 2) this.compute(a);
        const s = a.spill;
        if (s && r < a.r + s.rows && c < a.c + s.cols) return spilled(s.v[(r - a.r) * s.cols + c - a.c]);
      }
      return EMPTY;
    }
    spills(sc) {
      const taken = new Set();
      for (const a of sc.anchors) {
        const s = a.spill;
        if (!s) continue;
        for (let r = 0; r < s.rows; r++) {
          for (let k = 0; k < s.cols; k++) {
            const pos = posKey(a.r + r, a.c + k);
            if ((r === 0 && k === 0) || taken.has(pos)) continue;
            taken.add(pos);
            this.values.set(cellKey(sc.id, sc.rowIds[a.r + r], sc.colIds[a.c + k]), spilled(s.v[r * s.cols + k]));
          }
        }
      }
    }
    callArray(n) {
      const fn = ARRAY_FUNCS[n.name];
      if (n.args.length < fn[0] || n.args.length > fn[1]) return ERR['#VALUE!'];
      return fn[2](this, n.args);
    }
    arr(n) {
      switch (n.t) {
        case N_REF: {
          const rr = n.res;
          if (!rr.ok) return ERR['#REF!'];
          const v = [];
          this.each(rr, (x) => { v.push(x); });
          return { rows: rows(rr), cols: cols(rr), v };
        }
        case N_CALL:
          if (ARRAY_FUNCS[n.name]) return this.callArray(n);
          break;
        case N_BIN: {
          let l = this.arr(n.args[0]);
          if (l.k) return l;
          for (let i = 0; i < n.ops.length; i++) {
            const r = this.arr(n.args[i + 1]);
            if (r.k) return r;
            l = broadcast(n.ops[i], l, r);
            if (l.k) return l;
          }
          return l;
        }
        case N_UN: case N_PCT: {
          const a = this.arr(n.arg);
          if (a.k) return a;
          return { rows: a.rows, cols: a.cols, v: a.v.map((x) => unaryValue(n, x)) };
        }
      }
      return { rows: 1, cols: 1, v: [this.eval(n)] };
    }
    optBool(args, i) {
      return i >= args.length || args[i].t === N_MISSING ? false : toBool(this.eval(args[i]));
    }
    optInt(args, i, def) {
      return i >= args.length || args[i].t === N_MISSING ? def : this.int(args[i]);
    }

    cellAt(sc, r, c) {
      const cl = sc.cells[r]?.[c];
      if (!cl || (!cl.f && cl.val.k === 'empty')) return sc.anchors.length ? this.spillAt(sc, r, c) : EMPTY;
      if (cl.state === 2) return cl.val;
      if (cl.state === 1) return ERR['#CYCLE!']; // unreachable: components are evaluated in dependency order
      this.compute(cl);
      return cl.val;
    }
    // Visits a range row by row, empty cells included; f returns false to stop.
    each(rr, f) {
      for (let r = rr.r0; r <= rr.r1; r++) for (let c = rr.c0; c <= rr.c1; c++) if (f(this.cellAt(rr.sc, r, c)) === false) return;
    }

    // A node as a single value; a multi-cell range here is #VALUE!.
    eval(n) {
      switch (n.t) {
        case N_NUM: return num(n.v);
        case N_STR: return str(n.v);
        case N_BOOL: return bool(n.v);
        case N_ERR: return ERR[n.v];
        case N_NAME: return ERR['#NAME?'];
        case N_MISSING: return EMPTY;
        case N_REF: {
          const rr = n.res;
          if (!rr.ok) return ERR['#REF!'];
          if (rr.r0 !== rr.r1 || rr.c0 !== rr.c1) return ERR['#VALUE!'];
          return this.cellAt(rr.sc, rr.r0, rr.c0);
        }
        case N_UN: {
          const v = this.eval(n.arg);
          if (!n.minus) return v;
          const x = toNum(v);
          if (typeof x !== 'number') return x;
          return num(n.minus % 2 ? -x : x);
        }
        case N_PCT: {
          let x = toNum(this.eval(n.arg));
          if (typeof x !== 'number') return x;
          for (let i = 1; i < n.p; i++) x = x / 100;
          return num(x / 100);
        }
        case N_BIN: {
          let v = this.eval(n.args[0]);
          for (let i = 0; i < n.ops.length; i++) v = binary(n.ops[i], v, this.eval(n.args[i + 1]));
          return v;
        }
        case N_CALL: {
          const fn = FUNCS[n.name];
          if (!fn) return ARRAY_FUNCS[n.name] ? ERR['#VALUE!'] : ERR['#NAME?'];
          if (n.args.length < fn[0] || (fn[1] >= 0 && n.args.length > fn[1])) return ERR['#VALUE!'];
          return fn[2](this, n.args);
        }
      }
      return ERR['#VALUE!'];
    }

    num(n) { return toNum(this.eval(n)); }
    // An argument as a number truncated toward zero, clamped to ±1e9.
    int(n) {
      const x = this.num(n);
      if (typeof x !== 'number') return x;
      return Math.trunc(Math.abs(x) > 1e9 ? Math.sign(x) * 1e9 : x);
    }
    text(n) {
      const v = this.eval(n);
      return isErr(v) ? v : toStr(v);
    }
  }

  // A reference argument: #VALUE! when not a reference, #REF! when it does not resolve.
  function refArg(n) {
    if (n.t !== N_REF) return ERR['#VALUE!'];
    return n.res.ok ? n.res : ERR['#REF!'];
  }
  const rows = (rr) => rr.r1 - rr.r0 + 1, cols = (rr) => rr.c1 - rr.c0 + 1;

  // SUM-like arguments: references give only their numbers, other arguments are coerced.
  function numbers(ev, args, f) {
    for (const a of args) {
      if (isArrayRoot(a)) {
        const arr = ev.callArray(a);
        if (arr.k) return arr;
        for (const v of arr.v) {
          if (v.k === 'num') f(v.v);
          else if (v.k === 'err') return v;
        }
        continue;
      }
      if (a.t === N_REF) {
        const rr = refArg(a);
        if (isErr(rr)) return rr;
        let e = null;
        ev.each(rr, (v) => {
          if (v.k === 'num') f(v.v);
          else if (v.k === 'err') return (e = v), false;
          return true;
        });
        if (e) return e;
        continue;
      }
      const x = ev.num(a);
      if (typeof x !== 'number') return x;
      f(x);
    }
    return null;
  }

  // Excel wildcards: * any run, ? one character, ~ escapes * ? ~; matching ignores case, by code point.
  function compilePattern(p) {
    const rs = [...goLower(p)], out = [];
    for (let i = 0; i < rs.length; i++) {
      const r = rs[i];
      if (r === '~' && i + 1 < rs.length && '*?~'.includes(rs[i + 1])) out.push({ r: rs[++i], kind: 'c' });
      else if (r === '*' || r === '?') out.push({ r, kind: r });
      else out.push({ r, kind: 'c' });
    }
    return out;
  }
  function match(p, text) {
    const s = [...goLower(text)];
    let pi = 0, si = 0, star = -1, mark = 0;
    while (si < s.length) {
      if (pi < p.length && (p[pi].kind === '?' || (p[pi].kind === 'c' && p[pi].r === s[si]))) pi++, si++;
      else if (pi < p.length && p[pi].kind === '*') star = pi, mark = si, pi++;
      else if (star >= 0) pi = star + 1, mark++, si = mark;
      else return false;
    }
    while (pi < p.length && p[pi].kind === '*') pi++;
    return pi === p.length;
  }

  // A COUNTIF/SUMIF test: a value, or text with an optional operator and wildcards for = and <>.
  function criterion(c) {
    if (c.k === 'empty') c = num(0); // a reference to an empty cell counts as 0, as Excel documents for COUNTIFS
    if (c.k === 'num') {
      const want = round15(c.v);
      return (v) => v.k === 'num' && round15(v.v) === want;
    }
    if (c.k === 'bool') return (v) => v.k === 'bool' && v.v === c.v;
    let s = c.v, op = '=', explicit = false;
    for (const p of ['<=', '>=', '<>', '<', '>', '=']) {
      if (s.startsWith(p)) {
        s = s.slice(p.length), op = p, explicit = true;
        break;
      }
    }
    const n = parseNumber(s), isNum = n !== null && s !== '', want = isNum ? round15(n) : 0, pat = compilePattern(s);
    const eq = (v) => {
      if (isNum) return v.k === 'num' && round15(v.v) === want;
      if (s === '' && explicit) return v.k === 'empty'; // "=" and "<>" test blank cells only
      if (s === '') return v.k === 'empty' || (v.k === 'str' && v.v === '');
      return v.k === 'str' && match(pat, v.v);
    };
    const ls = goLower(s);
    return (v) => {
      if (v.k === 'err') return false;
      if (op === '=') return eq(v);
      if (op === '<>') return !eq(v);
      let d;
      if (isNum && v.k === 'num') {
        const x = round15(v.v);
        d = x < want ? -1 : x > want ? 1 : 0;
      } else if (!isNum && v.k === 'str') d = cmpCP(goLower(v.v), ls);
      else return false;
      return op === '<' ? d < 0 : op === '<=' ? d <= 0 : op === '>' ? d > 0 : d >= 0;
    };
  }

  const sameKey = (a, b) => a.k === b.k && a.k !== 'empty' && a.k !== 'err' && compare(a, b) === 0;
  // Exact match where a text lookup value is a wildcard pattern (MATCH 0, VLOOKUP FALSE).
  function exactWild(v, keys) {
    if (v.k !== 'str') return find(v, keys, 0);
    const p = compilePattern(v.v);
    return keys.findIndex((k) => k.k === 'str' && match(p, k.v));
  }
  // Exact (0), largest <= v (1) or smallest >= v (-1); approximate scans stop at the first key of v's type past it.
  function find(v, keys, mode) {
    let found = -1;
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      if (mode === 0) {
        if (sameKey(k, v)) return i;
        continue;
      }
      if (k.k !== v.k || (k.k !== 'num' && k.k !== 'str')) continue;
      if (compare(k, v) * mode <= 0) found = i;
      else break;
    }
    return found;
  }
  function line(ev, rr) {
    if (rows(rr) !== 1 && cols(rr) !== 1) return null;
    const out = [];
    ev.each(rr, (v) => { out.push(v); });
    return out;
  }

  // Rounds the 15-digit value of x to d digits; negative d divides by 10^-d rather than multiplying by an inexact 10^d.
  const HALF = 0, UP = 1, DOWN = 2;
  function roundTo(x, d, mode) {
    if (d > 15) return x;
    if (d < -308) return 0;
    const scale = goPow(10, Math.abs(d)), v = d >= 0 ? x * scale : x / scale;
    if (!Number.isFinite(v)) return x; // already whole at that many digits
    let a = Math.abs(round15(v));
    a = mode === HALF ? Math.floor(a + 0.5) : mode === UP ? Math.ceil(a) : Math.floor(a);
    const r = v < 0 || Object.is(v, -0) ? -a : a;
    return d >= 0 ? r / scale : r * scale;
  }

  // TEXT format items: a literal or a code (0 # , . % or a run of one date letter).
  function fmtItems(f) {
    const rs = [...f], items = [];
    let isDate = false;
    for (let i = 0; i < rs.length; i++) {
      const r = rs[i], cp = r.codePointAt(0), lr = String.fromCharCode(cp < 128 ? cp | 0x20 : 0);
      if (r === '"') {
        let j = i + 1;
        while (j < rs.length && rs[j] !== '"') j++;
        items.push({ lit: rs.slice(i + 1, Math.min(j, rs.length)).join(''), code: '' });
        i = j;
      } else if (r === '\\' && i + 1 < rs.length) items.push({ lit: rs[++i], code: '' });
      else if ('0#,.%'.includes(r)) items.push({ lit: '', code: r });
      else if (cp < 128 && 'dmyhs'.includes(lr)) {
        let j = i;
        while (j < rs.length && rs[j].codePointAt(0) < 128 && String.fromCharCode(rs[j].codePointAt(0) | 0x20) === lr) j++;
        items.push({ lit: '', code: lr.repeat(j - i) });
        isDate = true;
        i = j - 1;
      } else items.push({ lit: r, code: '' });
    }
    return { items, isDate };
  }

  // A TEXT format code: en-style codes, vi-VN output ("." groups, "," decimals); null when the date is out of range.
  function formatText(x, f) {
    const { items, isDate } = fmtItems(f);
    if (isDate) return formatDate(x, items);
    let prefix = '', suffix = '', pat = '', pct = false;
    for (const it of items) {
      let lit = it.lit;
      if (it.code === '%') pct = true, lit = '%';
      else if (it.code !== '') {
        pat += it.code;
        continue;
      }
      if (pat === '') prefix += lit;
      else suffix += lit;
    }
    if (pat === '' && !pct) return prefix; // no digit codes: the format is literal text
    const dot = pat.indexOf('.');
    let intPat = dot < 0 ? pat : pat.slice(0, dot), decPat = dot < 0 ? '' : pat.slice(dot + 1);
    // Commas right before the decimal point or at the end scale by 1,000 each: "#,##0," shows thousands.
    const ti = intPat.replace(/,+$/, ''), td = decPat.replace(/,+$/, '');
    x /= goPow(1000, intPat.length - ti.length + decPat.length - td.length);
    intPat = ti, decPat = td.replaceAll(',', '');
    const decMin = decPat.split('0').length - 1, decMax = decMin + decPat.split('#').length - 1;
    if (pct) x *= 100;
    const r = roundTo(x, decMax, HALF);
    let [ip, dp = ''] = fixedGo(r, decMax).split('.');
    while (dp.length > decMin && dp.endsWith('0')) dp = dp.slice(0, -1);
    ip = ip.replace(/^0+/, '');
    const zeros = intPat.split('0').length - 1;
    if (ip.length < zeros) ip = '0'.repeat(zeros - ip.length) + ip;
    if (intPat.includes(',')) ip = ip.replace(/\B(?=(\d{3})+$)/g, '.');
    let out = prefix + ip;
    if (dp) out += ',' + dp;
    if (r < 0) out = '-' + out;
    return out + suffix;
  }

  // y m d h s codes; m/mm means minutes right after an hour code or right before a seconds code.
  function formatDate(x, items) {
    const t = dateAt(x);
    if (!t) return null;
    const codes = items.filter((it) => it.code);
    const pad2 = (v) => String(v).padStart(2, '0');
    let out = '', ci = 0;
    for (const it of items) {
      if (!it.code) {
        out += it.lit;
        continue;
      }
      const prev = ci > 0 ? codes[ci - 1].code : '', next = ci + 1 < codes.length ? codes[ci + 1].code : '';
      ci++;
      const n = it.code.length, pad = (v) => (n === 1 ? String(v) : pad2(v));
      switch (it.code[0]) {
        case 'y': out += n <= 2 ? pad2(t.y % 100) : String(t.y).padStart(4, '0'); break;
        case 'm': out += prev.startsWith('h') || next.startsWith('s') ? pad(t.mi) : pad(t.mo); break;
        case 'd': out += pad(t.d); break;
        case 'h': out += pad(t.h); break;
        case 's': out += pad(t.s); break;
      }
    }
    return out;
  }

  // ---- functions (funcs.go): [min args, max args (-1 any), fn] ----
  const FUNCS = {
    SUM: [1, -1, (ev, a) => {
      let s = 0;
      return numbers(ev, a, (x) => { s += x; }) || num(s);
    }],
    AVERAGE: [1, -1, (ev, a) => {
      let s = 0, n = 0;
      const e = numbers(ev, a, (x) => { s += x; n++; });
      return e || (n === 0 ? ERR['#DIV/0!'] : num(s / n));
    }],
    MIN: [1, -1, (ev, a) => extreme(ev, a, -1)],
    MAX: [1, -1, (ev, a) => extreme(ev, a, 1)],
    COUNT: [1, -1, (ev, a) => {
      let n = 0;
      for (const x of a) {
        if (isArrayRoot(x)) {
          const arr = ev.callArray(x);
          if (!arr.k) for (const v of arr.v) if (v.k === 'num') n++;
          continue;
        }
        if (x.t === N_REF) {
          if (x.res.ok) ev.each(x.res, (v) => { if (v.k === 'num') n++; });
          continue;
        }
        const v = ev.eval(x);
        if (!isErr(v) && typeof toNum(v) === 'number') n++;
      }
      return num(n);
    }],
    COUNTA: [1, -1, (ev, a) => {
      let n = 0;
      for (const x of a) {
        if (isArrayRoot(x)) {
          const arr = ev.callArray(x);
          if (arr.k) n++;
          else for (const v of arr.v) if (v.k !== 'empty') n++;
        } else if (x.t !== N_REF) n++;
        else if (x.res.ok) ev.each(x.res, (v) => { if (v.k !== 'empty') n++; });
      }
      return num(n);
    }],
    COUNTIF: [2, 2, (ev, a) => {
      const rr = refArg(a[0]);
      if (isErr(rr)) return rr;
      const c = ev.eval(a[1]);
      if (isErr(c)) return c;
      const test = criterion(c);
      let n = 0;
      ev.each(rr, (v) => { if (test(v)) n++; });
      return num(n);
    }],
    SUMIF: [2, 3, (ev, a) => {
      const rr = refArg(a[0]);
      if (isErr(rr)) return rr;
      const sum = a.length === 3 ? refArg(a[2]) : rr;
      if (isErr(sum)) return sum;
      const c = ev.eval(a[1]);
      if (isErr(c)) return c;
      const test = criterion(c);
      let s = 0;
      for (let r = 0; r < rows(rr); r++) {
        for (let k = 0; k < cols(rr); k++) {
          if (!test(ev.cellAt(rr.sc, rr.r0 + r, rr.c0 + k))) continue;
          const v = ev.cellAt(sum.sc, sum.r0 + r, sum.c0 + k);
          if (isErr(v)) return v;
          if (v.k === 'num') s += v.v;
        }
      }
      return num(s);
    }],
    IF: [2, 3, (ev, a) => {
      const b = toBool(ev.eval(a[0]));
      if (typeof b !== 'boolean') return b;
      if (b) return ev.eval(a[1]);
      return a.length === 3 ? ev.eval(a[2]) : FALSE;
    }],
    IFERROR: [2, 2, (ev, a) => {
      const v = ev.eval(a[0]);
      return isErr(v) ? ev.eval(a[1]) : v;
    }],
    AND: [1, -1, (ev, a) => logical(ev, a, true)],
    OR: [1, -1, (ev, a) => logical(ev, a, false)],
    NOT: [1, 1, (ev, a) => {
      const b = toBool(ev.eval(a[0]));
      return typeof b === 'boolean' ? bool(!b) : b;
    }],
    ROUND: [2, 2, (ev, a) => round(ev, a, HALF)],
    ROUNDUP: [2, 2, (ev, a) => round(ev, a, UP)],
    ROUNDDOWN: [2, 2, (ev, a) => round(ev, a, DOWN)],
    ABS: [1, 1, (ev, a) => math1(ev, a, Math.abs)],
    INT: [1, 1, (ev, a) => math1(ev, a, Math.floor)],
    MOD: [2, 2, (ev, a) => {
      const x = ev.num(a[0]);
      if (typeof x !== 'number') return x;
      const y = ev.num(a[1]);
      if (typeof y !== 'number') return y;
      return y === 0 ? ERR['#DIV/0!'] : num(x - y * Math.floor(x / y));
    }],
    VLOOKUP: [3, 4, (ev, a) => {
      const v = ev.eval(a[0]);
      if (isErr(v)) return v;
      const rr = refArg(a[1]);
      if (isErr(rr)) return rr;
      const col = ev.int(a[2]);
      if (typeof col !== 'number') return col;
      let approx = true;
      if (a.length === 4) {
        approx = toBool(ev.eval(a[3]));
        if (typeof approx !== 'boolean') return approx;
      }
      if (col < 1) return ERR['#VALUE!'];
      if (col > cols(rr)) return ERR['#REF!'];
      const keys = [];
      for (let r = 0; r < rows(rr); r++) keys.push(ev.cellAt(rr.sc, rr.r0 + r, rr.c0));
      const i = approx ? find(v, keys, 1) : exactWild(v, keys);
      return i < 0 ? ERR['#N/A'] : ev.cellAt(rr.sc, rr.r0 + i, rr.c0 + col - 1);
    }],
    XLOOKUP: [3, 4, (ev, a) => {
      const v = ev.eval(a[0]);
      if (isErr(v)) return v;
      const look = refArg(a[1]);
      if (isErr(look)) return look;
      const ret = refArg(a[2]);
      if (isErr(ret)) return ret;
      const keys = line(ev, look), vals = line(ev, ret);
      if (!keys || !vals || keys.length !== vals.length) return ERR['#VALUE!'];
      const i = find(v, keys, 0);
      if (i >= 0) return vals[i];
      return a.length === 4 ? ev.eval(a[3]) : ERR['#N/A'];
    }],
    MATCH: [2, 3, (ev, a) => {
      const v = ev.eval(a[0]);
      if (isErr(v)) return v;
      const rr = refArg(a[1]);
      if (isErr(rr)) return rr;
      let mode = 1;
      if (a.length === 3) {
        const t = ev.num(a[2]);
        if (typeof t !== 'number') return t;
        mode = t < 0 ? -1 : t > 0 ? 1 : 0; // any positive type is 1, any negative -1, as Excel
      }
      const keys = line(ev, rr);
      if (!keys) return ERR['#N/A'];
      const i = mode === 0 ? exactWild(v, keys) : find(v, keys, mode);
      return i < 0 ? ERR['#N/A'] : num(i + 1);
    }],
    INDEX: [2, 3, (ev, a) => {
      const rr = refArg(a[0]);
      if (isErr(rr)) return rr;
      let r = ev.int(a[1]), c = 1;
      if (typeof r !== 'number') return r;
      if (a.length === 3) {
        c = ev.int(a[2]);
        if (typeof c !== 'number') return c;
      } else if (rows(rr) === 1) c = r, r = 1;
      else if (cols(rr) !== 1) return ERR['#VALUE!'];
      if (r < 1 || c < 1) return ERR['#VALUE!'];
      if (r > rows(rr) || c > cols(rr)) return ERR['#REF!'];
      return ev.cellAt(rr.sc, rr.r0 + r - 1, rr.c0 + c - 1);
    }],
    CONCAT: [1, -1, (ev, a) => {
      const parts = [];
      let n = 0;
      const add = (s) => (parts.push(s), (n += cpLen(s)) <= MAX_TEXT);
      for (const x of a) {
        if (x.t === N_REF) {
          const rr = refArg(x);
          if (isErr(rr)) return rr;
          let e = null;
          ev.each(rr, (v) => {
            if (isErr(v)) return (e = v), false;
            if (!add(toStr(v))) return (e = ERR['#VALUE!']), false;
            return true;
          });
          if (e) return e;
          continue;
        }
        const v = ev.eval(x);
        if (isErr(v)) return v;
        if (!add(toStr(v))) return ERR['#VALUE!'];
      }
      return str(parts.join(''));
    }],
    LEN: [1, 1, (ev, a) => {
      const s = ev.text(a[0]);
      return typeof s === 'string' ? num(cpLen(s)) : s;
    }],
    LEFT: [1, 2, (ev, a) => cut(ev, a, 'L')],
    RIGHT: [1, 2, (ev, a) => cut(ev, a, 'R')],
    MID: [3, 3, (ev, a) => cut(ev, a, 'M')],
    UPPER: [1, 1, (ev, a) => text1(ev, a, goUpper)],
    LOWER: [1, 1, (ev, a) => text1(ev, a, (s) => mapCase(s, false))],
    TRIM: [1, 1, (ev, a) => text1(ev, a, (s) => s.split(' ').filter(Boolean).join(' '))],
    TEXT: [2, 2, (ev, a) => {
      const v = ev.eval(a[0]);
      if (isErr(v)) return v;
      const f = ev.text(a[1]);
      if (typeof f !== 'string') return f;
      if (v.k === 'bool') return str(toStr(v));
      if (v.k === 'str' && parseNumber(v.v) === null) return v;
      const x = toNum(v);
      if (typeof x !== 'number') return x;
      const s = formatText(x, f);
      return s === null ? ERR['#VALUE!'] : joinText([s]);
    }],
    TODAY: [0, 0, (ev) => {
      const t = clock(ev.now, ev.tz);
      return num(serialYMD(t.y, t.mo, t.d));
    }],
    // serial + ((h*60+m)*60+s)*1000+ms over 86,400,000, in that order, as Go computes it.
    NOW: [0, 0, (ev) => {
      const t = clock(ev.now, ev.tz);
      return num(serialYMD(t.y, t.mo, t.d) + (((t.h * 60 + t.mi) * 60 + t.s) * 1000 + t.ms) / 86400000);
    }],
    DATE: [3, 3, (ev, a) => {
      const p = [];
      for (const x of a) {
        const v = ev.num(x);
        if (typeof v !== 'number') return v;
        if (Math.abs(v) > 1e6) return ERR['#NUM!'];
        p.push(Math.trunc(v));
      }
      if (p[0] >= 0 && p[0] < 1900) p[0] += 1900;
      if (p[0] < 0 || p[0] > 9999) return ERR['#NUM!'];
      // Days added to the month's first serial, so Excel's 1900-02-29 (60) is reachable.
      const s = serialYMD(p[0], p[1], 1) + p[2] - 1;
      return s < 0 || s >= MAX_SERIAL ? ERR['#NUM!'] : num(s);
    }],
    YEAR: [1, 1, (ev, a) => datePart(ev, a, 'y')],
    MONTH: [1, 1, (ev, a) => datePart(ev, a, 'mo')],
    DAY: [1, 1, (ev, a) => datePart(ev, a, 'd')],
  };

  const isArrayRoot = (n) => n.t === N_CALL && Boolean(ARRAY_FUNCS[n.name]);
  const spilled = (v) => (v.k === 'empty' ? num(0) : v);

  function anchorEdges(c) {
    const seen = new Set(), base = c.refs.length;
    for (let i = 0; i < base; i++) {
      const rr = c.refs[i];
      for (const a of rr.sc.anchors) {
        if (a.r > rr.r1) break;
        if (a !== c && a.c <= rr.c1 && !seen.has(a)) {
          seen.add(a);
          c.refs.push({ sc: a.sc, r0: a.r, r1: a.r, c0: a.c, c1: a.c, ok: true });
        }
      }
    }
  }

  function unaryValue(n, v) {
    if (n.t === N_UN) {
      if (!n.minus) return v;
      const x = toNum(v);
      if (typeof x !== 'number') return x;
      return num(n.minus % 2 ? -x : x);
    }
    let x = toNum(v);
    if (typeof x !== 'number') return x;
    for (let i = 1; i < n.p; i++) x = x / 100;
    return num(x / 100);
  }

  function broadcast(op, l, r) {
    let shape = l;
    if (l.v.length === 1) shape = r;
    else if (r.v.length !== 1 && (r.rows !== l.rows || r.cols !== l.cols)) return ERR['#VALUE!'];
    const pick = (a, i) => (a.v.length === 1 ? a.v[0] : a.v[i]);
    const v = new Array(shape.rows * shape.cols);
    for (let i = 0; i < v.length; i++) v[i] = binary(op, pick(l, i), pick(r, i));
    return { rows: shape.rows, cols: shape.cols, v };
  }

  const pickRows = (a, idx) => ({ rows: idx.length, cols: a.cols, v: idx.flatMap((r) => a.v.slice(r * a.cols, (r + 1) * a.cols)) });
  function transpose(a) {
    const v = new Array(a.v.length);
    for (let r = 0; r < a.rows; r++) for (let c = 0; c < a.cols; c++) v[c * a.rows + r] = a.v[r * a.cols + c];
    return { rows: a.cols, cols: a.rows, v };
  }
  const range = (n) => Array.from({ length: n }, (_, i) => i);

  const VI_ALPHABET = [...'aăâbcdđeêfghijklmnoôơpqrstuưvwxyz'];
  const VI_TONED = { a: 'aàảãáạ', ă: 'ăằẳẵắặ', â: 'âầẩẫấậ', e: 'eèẻẽéẹ', ê: 'êềểễếệ', i: 'iìỉĩíị', o: 'oòỏõóọ', ô: 'ôồổỗốộ', ơ: 'ơờởỡớợ', u: 'uùủũúụ', ư: 'ưừửữứự', y: 'yỳỷỹýỵ' };
  const VI_LETTERS = new Map(VI_ALPHABET.map((ch, i) => [ch, [i, 0]]));
  for (const [base, forms] of Object.entries(VI_TONED)) [...forms].forEach((ch, tone) => { if (ch !== base) VI_LETTERS.set(ch, [VI_LETTERS.get(base)[0], tone]); });
  function viKey(s) {
    const k = { primary: [], tone: [], upper: [] };
    for (const ch of s) {
      const low = mapCase(ch, false), l = VI_LETTERS.get(low), cp = low.codePointAt(0);
      let prim = 1000000 + cp, tone = 0;
      if (l) prim = 3000000 + l[0], tone = l[1];
      else if (/\p{L}/u.test(low)) prim = 3000100 + cp;
      else if (/\p{Nd}/u.test(low)) prim = 2000000 + cp;
      k.primary.push(prim), k.tone.push(tone), k.upper.push(low !== ch ? 1 : 0);
    }
    return k;
  }
  function cmpInts(a, b) {
    for (let i = 0; i < Math.min(a.length, b.length); i++) if (a[i] !== b[i]) return a[i] < b[i] ? -1 : 1;
    return a.length === b.length ? 0 : a.length < b.length ? -1 : 1;
  }
  function compareVietnamese(a, b) {
    if (a === b) return 0;
    const x = viKey(a), y = viKey(b);
    return cmpInts(x.primary, y.primary) || cmpInts(x.tone, y.tone) || cmpInts(x.upper, y.upper) || cmpCP(a, b);
  }

  const SORT_RANK = { num: 0, str: 1, bool: 2, err: 3 };
  function sortValCmp(a, b, desc) {
    const ea = a.k === 'empty', eb = b.k === 'empty';
    if (ea || eb) return ea - eb;
    let c = SORT_RANK[a.k] - SORT_RANK[b.k];
    if (c === 0) {
      if (a.k === 'num') c = a.v < b.v ? -1 : a.v > b.v ? 1 : 0;
      else if (a.k === 'str') c = compareVietnamese(a.v, b.v);
      else if (a.k === 'bool') c = +a.v - +b.v;
      else c = cmpCP(a.v, b.v);
    }
    return desc ? -c : c;
  }
  function uniqueKey(v) {
    switch (v.k) {
      case 'num': return 'n' + String(round15(v.v) + 0);
      case 'str': return 's' + goLower(v.v);
      case 'bool': return 'b' + toStr(v);
      case 'err': return 'e' + v.v;
    }
    return 'z';
  }

  const ARRAY_FUNCS = {
    FILTER: [2, 3, (ev, a) => {
      const arr = ev.arr(a[0]);
      if (arr.k) return arr;
      const inc = ev.arr(a[1]);
      if (inc.k) return inc;
      const byRow = inc.cols === 1 && inc.rows === arr.rows;
      if (!byRow && (inc.rows !== 1 || inc.cols !== arr.cols)) return ERR['#VALUE!'];
      const keep = [];
      for (let i = 0; i < inc.v.length; i++) {
        const b = toBool(inc.v[i]);
        if (typeof b !== 'boolean') return b;
        if (b) keep.push(i);
      }
      if (!keep.length) return a.length === 3 && a[2].t !== N_MISSING ? ev.arr(a[2]) : ERR['#CALC!'];
      return byRow ? pickRows(arr, keep) : transpose(pickRows(transpose(arr), keep));
    }],
    SORT: [1, 4, (ev, a) => {
      let arr = ev.arr(a[0]);
      if (arr.k) return arr;
      const idx = ev.optInt(a, 1, 1);
      if (typeof idx !== 'number') return idx;
      const order = ev.optInt(a, 2, 1);
      if (typeof order !== 'number') return order;
      const byCol = ev.optBool(a, 3);
      if (typeof byCol !== 'boolean') return byCol;
      if (byCol) arr = transpose(arr);
      if (idx < 1 || idx > arr.cols || (order !== 1 && order !== -1)) return ERR['#VALUE!'];
      const order2 = range(arr.rows).sort((x, y) => sortValCmp(arr.v[x * arr.cols + idx - 1], arr.v[y * arr.cols + idx - 1], order === -1));
      const out = pickRows(arr, order2);
      return byCol ? transpose(out) : out;
    }],
    UNIQUE: [1, 3, (ev, a) => {
      let arr = ev.arr(a[0]);
      if (arr.k) return arr;
      const byCol = ev.optBool(a, 1);
      if (typeof byCol !== 'boolean') return byCol;
      const once = ev.optBool(a, 2);
      if (typeof once !== 'boolean') return once;
      if (byCol) arr = transpose(arr);
      const keys = range(arr.rows).map((r) => arr.v.slice(r * arr.cols, (r + 1) * arr.cols).map((x) => uniqueKey(x) + '\0').join(''));
      const count = new Map();
      for (const k of keys) count.set(k, (count.get(k) || 0) + 1);
      const seen = new Set(), keep = [];
      keys.forEach((k, r) => {
        if (!seen.has(k) && (!once || count.get(k) === 1)) keep.push(r);
        seen.add(k);
      });
      if (!keep.length) return ERR['#CALC!'];
      const out = pickRows(arr, keep);
      return byCol ? transpose(out) : out;
    }],
  };

  function ifs(ev, target, pairs, f) {
    if (!pairs.length || pairs.length % 2) return ERR['#VALUE!'];
    let shape = null;
    if (target) {
      shape = refArg(target);
      if (isErr(shape)) return shape;
    }
    const ranges = [], tests = [];
    for (let i = 0; i < pairs.length; i += 2) {
      const rr = refArg(pairs[i]);
      if (isErr(rr)) return rr;
      shape ??= rr;
      if (rows(rr) !== rows(shape) || cols(rr) !== cols(shape)) return ERR['#VALUE!'];
      const c = ev.eval(pairs[i + 1]);
      if (isErr(c)) return c;
      ranges.push(rr), tests.push(criterion(c));
    }
    for (let r = 0; r < rows(shape); r++) {
      for (let k = 0; k < cols(shape); k++) {
        if (!ranges.every((rr, i) => tests[i](ev.cellAt(rr.sc, rr.r0 + r, rr.c0 + k)))) continue;
        const e = f(target ? ev.cellAt(shape.sc, shape.r0 + r, shape.c0 + k) : EMPTY);
        if (e) return e;
      }
    }
    return null;
  }
  const numIn = (add) => (v) => {
    if (v.k === 'err') return v;
    if (v.k === 'num') add(v.v);
    return null;
  };
  Object.assign(FUNCS, {
    SUMIFS: [3, -1, (ev, a) => {
      let s = 0;
      return ifs(ev, a[0], a.slice(1), numIn((x) => { s += x; })) || num(s);
    }],
    COUNTIFS: [2, -1, (ev, a) => {
      let n = 0;
      return ifs(ev, null, a, () => { n++; return null; }) || num(n);
    }],
    AVERAGEIFS: [3, -1, (ev, a) => {
      let s = 0, n = 0;
      const e = ifs(ev, a[0], a.slice(1), numIn((x) => { s += x; n++; }));
      return e || (n === 0 ? ERR['#DIV/0!'] : num(s / n));
    }],
  });

  const PIVOT_FNS = { sum: loc('Tổng'), count: loc('Số lượng'), avg: loc('Trung bình'), min: loc('Nhỏ nhất'), max: loc('Lớn nhất') };
  const PIVOT_TOTAL = loc('Tổng cộng'), PIVOT_BLANK = loc('(trống)');
  const keyCell = (v) => (v.k === 'empty' ? str(PIVOT_BLANK) : v);
  function pivotValue(a, fn) {
    if (!a || !a.records) return EMPTY;
    if (fn === 'sum') return num(a.sum);
    if (fn === 'count') return num(a.filled);
    if (!a.nums) return EMPTY;
    return num(fn === 'avg' ? a.sum / a.nums : fn === 'min' ? a.lo : a.hi);
  }
  function pivotTable(g, values, d) {
    const tab = strOf(own(d, 'tab'));
    let toks;
    try {
      toks = lex('=' + strOf(own(d, 'range')), true);
    } catch (_) {
      return null;
    }
    if (toks.length !== 2 || toks[0].kind !== T_REF) return null;
    const s = resolve(g, tab, toks[0].ref);
    if (!s.ok) return null;
    const inRange = (id) => {
      const n = g.cols.get(tab).rank.get(id) || 0;
      return n >= s.c0 && n <= s.c1 ? n : 0;
    };
    const fields = (f) => (Array.isArray(own(d, f)) ? own(d, f) : []).map(inRange).filter((n) => n > 0);
    const rowF = fields('rows'), colF = fields('cols');
    const valFs = (Array.isArray(own(d, 'vals')) ? own(d, 'vals') : []).map((v) => ({ col: inRange(own(v, 'c')), fn: own(v, 'fn') }))
      .filter((v) => v.col > 0 && PIVOT_FNS[v.fn]);
    if (!valFs.length) return null;
    const at = (r, c) => values.get(cellKey(tab, g.rowId(tab, r), g.colId(tab, c))) || EMPTY;
    const label = (c) => toStr(at(s.r0, c)) || loc('Cột ') + colName(c);
    const keyOf = (r, cols) => {
      const vals = cols.map((c) => at(r, c));
      return { key: vals.map((v) => uniqueKey(v) + '\0').join(''), vals };
    };
    const rowKeys = new Map(), colKeys = new Map(), accs = new Map();
    const acc = (rk, ck, vi) => {
      const k = rk + '\x01' + ck + '\x01' + vi;
      if (!accs.has(k)) accs.set(k, { records: 0, filled: 0, nums: 0, sum: 0, lo: 0, hi: 0 });
      return accs.get(k);
    };
    for (let r = s.r0 + 1; r <= s.r1; r++) {
      let blank = true;
      for (let c = s.c0; c <= s.c1 && blank; c++) blank = at(r, c).k === 'empty';
      if (blank) continue;
      const rk = keyOf(r, rowF), ck = keyOf(r, colF);
      rowKeys.set(rk.key, rk), colKeys.set(ck.key, ck);
      valFs.forEach((v, vi) => {
        const x = at(r, v.col);
        for (const rkey of [rk.key, '*']) {
          for (const ckey of [ck.key, '*']) {
            const a = acc(rkey, ckey, vi);
            a.records++;
            if (x.k !== 'empty') a.filled++;
            if (x.k === 'num') {
              if (!a.nums) a.lo = a.hi = x.v;
              a.nums++, a.sum += x.v, a.lo = Math.min(a.lo, x.v), a.hi = Math.max(a.hi, x.v);
            }
          }
        }
      });
    }
    const sorted = (m, limit) => [...m.values()].sort((a, b) => {
      for (let i = 0; i < a.vals.length; i++) {
        const c = sortValCmp(a.vals[i], b.vals[i], false);
        if (c) return c;
      }
      return cmpCP(a.key, b.key);
    }).slice(0, limit);
    const rks = rowF.length ? sorted(rowKeys, 1000) : [{ key: '*', vals: [] }];
    const cks = colF.length ? sorted(colKeys, 50) : [{ key: '', vals: [] }];
    const valLabel = (v) => PIVOT_FNS[v.fn] + ' ' + label(v.col);
    const header = rowF.map((c) => str(label(c))), columns = [];
    for (const ck of cks) {
      valFs.forEach((v, vi) => {
        let name = valLabel(v);
        if (colF.length) {
          name = ck.vals.map((x) => toStr(keyCell(x))).join(' / ');
          if (valFs.length > 1) name += ' · ' + valLabel(v);
        }
        header.push(str(name)), columns.push([ck.key, vi]);
      });
    }
    if (colF.length) {
      valFs.forEach((v, vi) => {
        header.push(str(PIVOT_TOTAL + (valFs.length > 1 ? ' · ' + valLabel(v) : ''))), columns.push(['*', vi]);
      });
    }
    const line = (lead, rk) => [...lead, ...columns.map(([ck, vi]) => pivotValue(accs.get(rk + '\x01' + ck + '\x01' + vi), valFs[vi].fn))];
    const out = [header, ...rks.map((rk) => line(rk.vals.map(keyCell), rk.key))];
    if (rowF.length) out.push(line([str(PIVOT_TOTAL), ...rowF.slice(1).map(() => EMPTY)], '*'));
    return out;
  }

  function extreme(ev, a, sign) {
    let best = 0, seen = false;
    const e = numbers(ev, a, (x) => {
      if (!seen || x * sign > best * sign) best = x, seen = true;
    });
    return e || num(best);
  }
  // AND/OR: references give their booleans and numbers, text and empty are skipped; nothing seen is #VALUE!.
  function logical(ev, args, and) {
    let acc = and, seen = false;
    const use = (b) => {
      seen = true;
      acc = and ? acc && b : acc || b;
    };
    for (const a of args) {
      if (a.t === N_REF) {
        const rr = refArg(a);
        if (isErr(rr)) return rr;
        let e = null;
        ev.each(rr, (v) => {
          if (v.k === 'bool') use(v.v);
          else if (v.k === 'num') use(v.v !== 0);
          else if (v.k === 'err') return (e = v), false;
          return true;
        });
        if (e) return e;
        continue;
      }
      const v = ev.eval(a);
      if (v.k === 'empty') continue;
      const b = toBool(v);
      if (typeof b !== 'boolean') return b;
      use(b);
    }
    return seen ? bool(acc) : ERR['#VALUE!'];
  }
  function round(ev, a, mode) {
    const x = ev.num(a[0]);
    if (typeof x !== 'number') return x;
    const d = ev.int(a[1]);
    if (typeof d !== 'number') return d;
    return num(roundTo(x, d, mode));
  }
  function math1(ev, a, f) {
    const x = ev.num(a[0]);
    return typeof x === 'number' ? num(f(x)) : x;
  }
  // LEFT, RIGHT or MID on code points.
  function cut(ev, a, which) {
    const s = ev.text(a[0]);
    if (typeof s !== 'string') return s;
    const rs = [...s];
    let start = 1, n = 1;
    if (which === 'M') {
      start = ev.int(a[1]);
      if (typeof start !== 'number') return start;
      n = ev.int(a[2]);
      if (typeof n !== 'number') return n;
      if (start < 1) return ERR['#VALUE!'];
    } else if (a.length === 2) {
      n = ev.int(a[1]);
      if (typeof n !== 'number') return n;
    }
    if (n < 0) return ERR['#VALUE!'];
    n = Math.min(n, rs.length);
    if (which === 'L') return str(rs.slice(0, n).join(''));
    if (which === 'R') return str(rs.slice(rs.length - n).join(''));
    if (start > rs.length) return str('');
    return str(rs.slice(start - 1, Math.min(start - 1 + n, rs.length)).join(''));
  }
  function text1(ev, a, f) {
    const s = ev.text(a[0]);
    return typeof s === 'string' ? str(f(s)) : s;
  }
  function datePart(ev, a, part) {
    const x = ev.num(a[0]);
    if (typeof x !== 'number') return x;
    const t = dateAt(Math.floor(x));
    return t ? num(t[part]) : ERR['#NUM!'];
  }

  // Every cell with an input -> its value, by cellKey(tab, row, col). tz defaults to meta.tz.
  function evalAll(src, now = new Date(), tz) {
    const g = loadGrid(src);
    return new Engine(g, now, tz ?? g.tz).evalAll();
  }

  // ---- incremental recalculation ----
  const posKey = (r, c) => r * 65536 + c;
  const RANGE_WORK = 5e5;

  function addsArray(state, edits) {
    return edits.some(([rowId, colId]) => {
      const v = own(own(own(own(state, 'rows'), rowId), colId), 'in');
      if (typeof v !== 'string' || v[0] !== '=') return false;
      try {
        return isArrayRoot(parse(v, true).node);
      } catch (_) {
        return false;
      }
    });
  }

  // Keeps values for a live state; cell edits recompute only the edited cells and the formulas that depend on
  // them (transitively), anything structural recomputes everything. update() returns the cellKeys that changed.
  class Recalc {
    constructor(state, now = new Date(), tz) {
      this.now = now;
      this.tzArg = tz;
      this.mark = 0;
      this.full(state);
    }
    get values() { return this.eng.values; }

    full(state) {
      this.state = state;
      const g = loadGrid(state);
      this.eng = new Engine(g, this.now, this.tzArg ?? g.tz);
      this.eng.evalAll();
      for (const sc of this.eng.sheets.values()) {
        sc.single = new Map();
        sc.ranges = new Set();
      }
      for (const sc of this.eng.sheets.values()) for (const c of sc.formulas) this.index(c, true);
    }

    // Reverse references: single cells by position, ranges in a set per referenced tab (and on the cell, for removal).
    index(c, add) {
      if (!add && c.rangeRefs) {
        for (const e of c.rangeRefs) e.rr.sc.ranges.delete(e);
        c.rangeRefs = null;
      }
      for (const rr of c.refs) {
        const sc = rr.sc;
        if (rr.r0 === rr.r1 && rr.c0 === rr.c1) {
          const k = posKey(rr.r0, rr.c0);
          let set = sc.single.get(k);
          if (add) {
            if (!set) sc.single.set(k, set = new Set());
            set.add(c);
          } else if (set) {
            set.delete(c);
            if (!set.size) sc.single.delete(k);
          }
        } else if (add) {
          const e = { rr, c };
          sc.ranges.add(e);
          (c.rangeRefs ??= []).push(e);
        }
      }
    }

    // Cell-only ops: the row was live before and after, at the same tab and place; returns the touched
    // [row id, col id] pairs, or null when anything structural may have changed.
    cellEdits(state, ops) {
      const out = [], g = this.eng.g;
      for (const o of ops) {
        const prev = own(own(this.state, 'rows'), o.id), next = own(own(state, 'rows'), o.id);
        if (o.coll !== 'rows' || !g.rowData.has(o.id) || !isObj(next) || own(next, 'gone') !== undefined ||
          own(next, 'tab') !== own(prev, 'tab') || own(next, 'at') !== own(prev, 'at')) return null;
        const keys = o.op === 'patch' && isObj(o.fields) ? Object.keys(o.fields) : new Set([...Object.keys(prev), ...Object.keys(next)]);
        for (const k of keys) if (!RESERVED.has(k)) out.push([o.id, k]);
      }
      return out;
    }

    update(state, ops, now) {
      const before = this.eng.values, seeds = [];
      const edits = this.cellEdits(state, ops || []);
      this.scanWork = 0;
      const nowChanged = now !== undefined && now.getTime() !== this.now.getTime();
      if (nowChanged) this.now = this.eng.now = now;
      if (!edits || this.eng.hasAnchors || addsArray(state, edits)) return this.refull(state, before, new Set());
      this.state = state;
      const eng = this.eng, g = eng.g, changed = new Set();
      for (const [rowId, colId] of edits) {
        const d = own(own(state, 'rows'), rowId);
        g.rowData.set(rowId, d);
        const sc = this.sheetOfRow(rowId);
        if (!sc) continue;
        const c = (sc.colRank.get(colId) || 0) - 1;
        if (c < 0) continue;
        const r = g.rows.get(sc.id).rank.get(rowId) - 1, old = sc.cells[r]?.[c];
        let input = own(own(d, colId), 'in');
        if (input === null) input = undefined;
        if (old && old.in === input) continue;
        if (old) {
          if (old.f) this.index(old, false), sc.formulas.delete(old);
          sc.cells[r][c] = undefined;
          eng.values.delete(cellKey(sc.id, rowId, colId));
        }
        changed.add(cellKey(sc.id, rowId, colId));
        if (input !== undefined) {
          const cell = eng.place(sc, r, c, input);
          if (cell.f) this.index(cell, true);
          else eng.setVal(cell, cell.val);
        }
        seeds.push([sc, r, c]);
      }
      if (nowChanged) {
        for (const sc of eng.sheets.values()) for (const f of sc.formulas) if (f.volatile) seeds.push([sc, f.r, f.c]);
      }
      // Dirty set: formulas at the seeds plus every formula that references a dirty position, transitively.
      // Each position scans its tab's ranges; past RANGE_WORK checks a full recompute is cheaper (e.g. running sums).
      const mark = ++this.mark, dirty = [], queue = [...seeds];
      let work = 0;
      const add = (f) => {
        if (f.mark === mark) return;
        f.mark = mark;
        dirty.push(f);
        queue.push([f.sc, f.r, f.c]);
      };
      while (queue.length) {
        const [sc, r, c] = queue.pop(), here = sc.cells[r]?.[c];
        this.scanWork = work += sc.ranges.size;
        if (work > RANGE_WORK) return this.refull(state, before, changed);
        if (here && here.f) add(here);
        sc.single.get(posKey(r, c))?.forEach(add);
        for (const e of sc.ranges) if (r >= e.rr.r0 && r <= e.rr.r1 && c >= e.rr.c0 && c <= e.rr.c1) add(e.c);
      }
      eng.run(dirty, (w) => w.mark === mark);
      for (const f of dirty) changed.add(cellKey(f.sc.id, f.sc.rowIds[f.r], f.sc.colIds[f.c]));
      return changed;
    }

    // Full recompute; returns the edited keys plus every value that differs from before.
    refull(state, before, changed) {
      this.full(state);
      const after = this.eng.values;
      for (const [k, v] of after) {
        const o = before.get(k);
        if (!o || o.k !== v.k || o.v !== v.v) changed.add(k);
      }
      for (const k of before.keys()) if (!after.has(k)) changed.add(k);
      return changed;
    }

    sheetOfRow(rowId) {
      const tab = strOf(own(this.eng.g.rowData.get(rowId), 'tab'));
      const sc = this.eng.sheets.get(tab);
      return sc && this.eng.g.rows.get(tab).rank.has(rowId) ? sc : null;
    }
  }

  // ---- display, paste and fill ----
  function decimalsOf(x) {
    const s = String(round15(x));
    if (s.includes('e')) {
      const [m, e] = s.split('e');
      return Math.min(Math.max(0, (m.split('.')[1] || '').length - Number(e)), 10);
    }
    const i = s.indexOf('.');
    return i >= 0 ? Math.min(s.length - i - 1, 10) : 0;
  }
  // The export's number format code (xlsx.go numFmtCode), so the grid and .xlsx show the same decimals.
  function numFmtCode(f, x) {
    const dec = (def, y) => {
      let n = def;
      // Clamped to Validate's 0..10, so a bad record cannot build a huge format.
      if (Number.isFinite(f.d)) n = Math.min(Math.max(Math.trunc(f.d), 0), 10);
      else if (def < 0) n = decimalsOf(y);
      return n <= 0 ? '' : '.' + '0'.repeat(n);
    };
    switch (f.k) {
      case 'num': return '#,##0' + dec(-1, x);
      case 'pct': return '0' + dec(-1, x * 100) + '%';
      case 'cur':
        if (f.cur === 'USD') return '"$"#,##0' + dec(2, 0);
        if (f.cur === 'EUR') return '#,##0' + dec(2, 0) + ' "€"';
        return '#,##0' + dec(0, 0) + ' "₫"';
      case 'date': return 'dd/mm/yyyy';
      case 'text': return '@';
    }
    return '';
  }
  // A value as the grid shows it (vi-VN): fmt applies to numbers; text, booleans and errors show as they are.
  function format(v, fmt) {
    if (!v || v.k === 'empty') return '';
    if (v.k !== 'num') return toStr(v) || (v.k === 'err' ? v.v : '');
    const code = isObj(fmt) ? numFmtCode(fmt, v.v) : '';
    if (code === '' || code === '@') return fmtGeneral(v.v);
    return formatText(v.v, code) ?? fmtGeneral(v.v);
  }

  // TSV from Sheets, Excel or Numbers: tabs and newlines split cells; a quoted cell may hold both, "" is a quote.
  function parsePaste(tsv) {
    const s = String(tsv).replace(/\r\n?/g, '\n').replace(/\n$/, '');
    const rowsOut = [];
    if (s === '') return rowsOut;
    let row = [], i = 0;
    for (;;) {
      let cell = null;
      if (s[i] === '"') {
        let j = i + 1, val = '';
        for (;;) {
          const q = s.indexOf('"', j);
          if (q < 0) break;
          val += s.slice(j, q);
          if (s[q + 1] === '"') {
            val += '"';
            j = q + 2;
            continue;
          }
          if (q + 1 === s.length || s[q + 1] === '\t' || s[q + 1] === '\n') cell = val, i = q + 1;
          break;
        }
      }
      if (cell === null) { // unquoted, or a stray quote: read up to the next tab or newline
        let j = i;
        while (j < s.length && s[j] !== '\t' && s[j] !== '\n') j++;
        cell = s.slice(i, j);
        i = j;
      }
      row.push(cell);
      if (i >= s.length) break;
      if (s[i] === '\n') rowsOut.push(row), row = [];
      i++;
    }
    rowsOut.push(row);
    return rowsOut;
  }

  // Moves the relative parts of A1 references by dRows/dCols (copy, paste, fill); a reference pushed off the sheet is #REF!.
  function shiftFormula(formula, dRows, dCols) {
    if (typeof formula !== 'string' || !formula.startsWith('=')) return formula;
    let toks;
    try {
      toks = parse(formula, false).toks;
    } catch (_) {
      return formula;
    }
    const MAXC = 18278, MAXR = 9999999;
    let out = '', prev = 0;
    for (const t of toks) {
      out += formula.slice(prev, t.start);
      prev = t.end;
      if (t.kind !== T_REF) {
        out += formula.slice(t.start, t.end);
        continue;
      }
      const r = t.ref, ends = r.isRange ? [r.a, r.b] : [r.a];
      let bad = false;
      const text = ends.map((e) => {
        let s = '';
        if (e.hasC) {
          const c = e.absC ? e.colN : e.colN + dCols;
          if (c < 1 || c > MAXC) bad = true;
          s += (e.absC ? '$' : '') + colName(c);
        }
        if (e.hasR) {
          const n = e.absR ? e.rowN : e.rowN + dRows;
          if (n < 1 || n > MAXR) bad = true;
          s += (e.absR ? '$' : '') + n;
        }
        return s;
      }).join(':');
      out += bad ? '#REF!' : formula.slice(t.start, r.body) + text;
    }
    return out;
  }

  window.SheetEngine = {
    keyBetween, nKeysBetween, validKey, rekey, needsRekey,
    parseInput, parseNumber, cellInput, nfc,
    loadGrid, toIdForm, toA1Form, colName, cellKey,
    evalAll, Recalc, format, numFmtCode, formatText, fmtGeneral,
    parsePaste, shiftFormula, compareVietnamese, pivotTable,
  };
})();
