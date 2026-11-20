function $() {
}
function F(t, e) {
  for (const n in e)
    t[n] = e[n];
  return t;
}
function L(t) {
  return t();
}
function k() {
  return /* @__PURE__ */ Object.create(null);
}
function g(t) {
  t.forEach(L);
}
function O(t) {
  return typeof t == "function";
}
function st(t, e) {
  return t != t ? e == e : t !== e || t && typeof t == "object" || typeof t == "function";
}
function H(t) {
  return Object.keys(t).length === 0;
}
function G(t, ...e) {
  if (t == null)
    return $;
  const n = t.subscribe(...e);
  return n.unsubscribe ? () => n.unsubscribe() : n;
}
function ot(t, e, n) {
  t.$$.on_destroy.push(G(e, n));
}
function at(t, e, n, i) {
  if (t) {
    const r = B(t, e, n, i);
    return t[0](r);
  }
}
function B(t, e, n, i) {
  return t[1] && i ? F(n.ctx.slice(), t[1](i(e))) : n.ctx;
}
function ft(t, e, n, i) {
  if (t[2] && i) {
    const r = t[2](i(n));
    if (e.dirty === void 0)
      return r;
    if (typeof r == "object") {
      const o = [], c = Math.max(e.dirty.length, r.length);
      for (let s = 0; s < c; s += 1)
        o[s] = e.dirty[s] | r[s];
      return o;
    }
    return e.dirty | r;
  }
  return e.dirty;
}
function _t(t, e, n, i, r, o) {
  if (r) {
    const c = B(e, n, i, o);
    t.p(c, r);
  }
}
function dt(t) {
  if (t.ctx.length > 32) {
    const e = [], n = t.ctx.length / 32;
    for (let i = 0; i < n; i++)
      e[i] = -1;
    return e;
  }
  return -1;
}
let w = false;
function J() {
  w = true;
}
function K() {
  w = false;
}
function Q(t, e, n, i) {
  for (; t < e; ) {
    const r = t + (e - t >> 1);
    n(r) <= i ? t = r + 1 : e = r;
  }
  return t;
}
function R(t) {
  if (t.hydrate_init)
    return;
  t.hydrate_init = true;
  let e = t.childNodes;
  if (t.nodeName === "HEAD") {
    const u = [];
    for (let l = 0; l < e.length; l++) {
      const f = e[l];
      f.claim_order !== void 0 && u.push(f);
    }
    e = u;
  }
  const n = new Int32Array(e.length + 1), i = new Int32Array(e.length);
  n[0] = -1;
  let r = 0;
  for (let u = 0; u < e.length; u++) {
    const l = e[u].claim_order, f = (r > 0 && e[n[r]].claim_order <= l ? r + 1 : Q(1, r, (x) => e[n[x]].claim_order, l)) - 1;
    i[u] = n[f] + 1;
    const a = f + 1;
    n[a] = u, r = Math.max(a, r);
  }
  const o = [], c = [];
  let s = e.length - 1;
  for (let u = n[r] + 1; u != 0; u = i[u - 1]) {
    for (o.push(e[u - 1]); s >= u; s--)
      c.push(e[s]);
    s--;
  }
  for (; s >= 0; s--)
    c.push(e[s]);
  o.reverse(), c.sort((u, l) => u.claim_order - l.claim_order);
  for (let u = 0, l = 0; u < c.length; u++) {
    for (; l < o.length && c[u].claim_order >= o[l].claim_order; )
      l++;
    const f = l < o.length ? o[l] : null;
    t.insertBefore(c[u], f);
  }
}
function W(t, e) {
  if (w) {
    for (R(t), (t.actual_end_child === void 0 || t.actual_end_child !== null && t.actual_end_child.parentNode !== t) && (t.actual_end_child = t.firstChild); t.actual_end_child !== null && t.actual_end_child.claim_order === void 0; )
      t.actual_end_child = t.actual_end_child.nextSibling;
    e !== t.actual_end_child ? (e.claim_order !== void 0 || e.parentNode !== t) && t.insertBefore(e, t.actual_end_child) : t.actual_end_child = e.nextSibling;
  } else
    (e.parentNode !== t || e.nextSibling !== null) && t.appendChild(e);
}
function ht(t, e, n) {
  w && !n ? W(t, e) : (e.parentNode !== t || e.nextSibling != n) && t.insertBefore(e, n || null);
}
function U(t) {
  t.parentNode && t.parentNode.removeChild(t);
}
function V(t) {
  return document.createElement(t);
}
function X(t) {
  return document.createElementNS("http://www.w3.org/2000/svg", t);
}
function S(t) {
  return document.createTextNode(t);
}
function mt() {
  return S(" ");
}
function pt() {
  return S("");
}
function yt(t, e, n, i) {
  return t.addEventListener(e, n, i), () => t.removeEventListener(e, n, i);
}
function Y(t, e, n) {
  n == null ? t.removeAttribute(e) : t.getAttribute(e) !== n && t.setAttribute(e, n);
}
function gt(t, e, n) {
  e in t ? t[e] = typeof t[e] == "boolean" && n === "" ? true : n : Y(t, e, n);
}
function Z(t) {
  return Array.from(t.childNodes);
}
function tt(t) {
  t.claim_info === void 0 && (t.claim_info = { last_index: 0, total_claimed: 0 });
}
function P(t, e, n, i, r = false) {
  tt(t);
  const o = (() => {
    for (let c = t.claim_info.last_index; c < t.length; c++) {
      const s = t[c];
      if (e(s)) {
        const u = n(s);
        return u === void 0 ? t.splice(c, 1) : t[c] = u, r || (t.claim_info.last_index = c), s;
      }
    }
    for (let c = t.claim_info.last_index - 1; c >= 0; c--) {
      const s = t[c];
      if (e(s)) {
        const u = n(s);
        return u === void 0 ? t.splice(c, 1) : t[c] = u, r ? u === void 0 && t.claim_info.last_index-- : t.claim_info.last_index = c, s;
      }
    }
    return i();
  })();
  return o.claim_order = t.claim_info.total_claimed, t.claim_info.total_claimed += 1, o;
}
function T(t, e, n, i) {
  return P(t, (r) => r.nodeName === e, (r) => {
    const o = [];
    for (let c = 0; c < r.attributes.length; c++) {
      const s = r.attributes[c];
      n[s.name] || o.push(s.name);
    }
    o.forEach((c) => r.removeAttribute(c));
  }, () => i(e));
}
function xt(t, e, n) {
  return T(t, e, n, V);
}
function bt(t, e, n) {
  return T(t, e, n, X);
}
function et(t, e) {
  return P(t, (n) => n.nodeType === 3, (n) => {
    const i = "" + e;
    if (n.data.startsWith(i)) {
      if (n.data.length !== i.length)
        return n.splitText(i.length);
    } else
      n.data = i;
  }, () => S(e), true);
}
function $t(t) {
  return et(t, " ");
}
function wt(t, e) {
  e = "" + e, t.data !== e && (t.data = e);
}
function vt(t, e) {
  t.value = e ?? "";
}
function Et(t, e, n, i) {
  n == null ? t.style.removeProperty(e) : t.style.setProperty(e, n, i ? "important" : "");
}
function Nt(t, e, n) {
  for (let i = 0; i < t.options.length; i += 1) {
    const r = t.options[i];
    if (r.__value === e) {
      r.selected = true;
      return;
    }
  }
  (!n || e !== void 0) && (t.selectedIndex = -1);
}
function St(t) {
  const e = t.querySelector(":checked");
  return e && e.__value;
}
function At(t, e, n) {
  t.classList[n ? "add" : "remove"](e);
}
function jt(t, e) {
  return new t(e);
}
let y;
function p(t) {
  y = t;
}
function q() {
  if (!y)
    throw new Error("Function called outside component initialization");
  return y;
}
function kt(t) {
  q().$$.on_mount.push(t);
}
function Ct(t) {
  q().$$.after_update.push(t);
}
const h = [], C = [];
let m = [];
const M = [], I = Promise.resolve();
let E = false;
function z() {
  E || (E = true, I.then(D));
}
function Mt() {
  return z(), I;
}
function N(t) {
  m.push(t);
}
const v = /* @__PURE__ */ new Set();
let d = 0;
function D() {
  if (d !== 0)
    return;
  const t = y;
  do {
    try {
      for (; d < h.length; ) {
        const e = h[d];
        d++, p(e), nt(e.$$);
      }
    } catch (e) {
      throw h.length = 0, d = 0, e;
    }
    for (p(null), h.length = 0, d = 0; C.length; )
      C.pop()();
    for (let e = 0; e < m.length; e += 1) {
      const n = m[e];
      v.has(n) || (v.add(n), n());
    }
    m.length = 0;
  } while (h.length);
  for (; M.length; )
    M.pop()();
  E = false, v.clear(), p(t);
}
function nt(t) {
  if (t.fragment !== null) {
    t.update(), g(t.before_update);
    const e = t.dirty;
    t.dirty = [-1], t.fragment && t.fragment.p(t.ctx, e), t.after_update.forEach(N);
  }
}
function it(t) {
  const e = [], n = [];
  m.forEach((i) => t.indexOf(i) === -1 ? e.push(i) : n.push(i)), n.forEach((i) => i()), m = e;
}
const b = /* @__PURE__ */ new Set();
let _;
function Lt() {
  _ = { r: 0, c: [], p: _ };
}
function Ot() {
  _.r || g(_.c), _ = _.p;
}
function rt(t, e) {
  t && t.i && (b.delete(t), t.i(e));
}
function Bt(t, e, n, i) {
  if (t && t.o) {
    if (b.has(t))
      return;
    b.add(t), _.c.push(() => {
      b.delete(t), i && (n && t.d(1), i());
    }), t.o(e);
  } else
    i && i();
}
function Pt(t) {
  t && t.c();
}
function Tt(t, e) {
  t && t.l(e);
}
function ct(t, e, n, i) {
  const { fragment: r, after_update: o } = t.$$;
  r && r.m(e, n), i || N(() => {
    const c = t.$$.on_mount.map(L).filter(O);
    t.$$.on_destroy ? t.$$.on_destroy.push(...c) : g(c), t.$$.on_mount = [];
  }), o.forEach(N);
}
function ut(t, e) {
  const n = t.$$;
  n.fragment !== null && (it(n.after_update), g(n.on_destroy), n.fragment && n.fragment.d(e), n.on_destroy = n.fragment = null, n.ctx = []);
}
function lt(t, e) {
  t.$$.dirty[0] === -1 && (h.push(t), z(), t.$$.dirty.fill(0)), t.$$.dirty[e / 31 | 0] |= 1 << e % 31;
}
function qt(t, e, n, i, r, o, c, s = [-1]) {
  const u = y;
  p(t);
  const l = t.$$ = { fragment: null, ctx: [], props: o, update: $, not_equal: r, bound: k(), on_mount: [], on_destroy: [], on_disconnect: [], before_update: [], after_update: [], context: new Map(e.context || (u ? u.$$.context : [])), callbacks: k(), dirty: s, skip_bound: false, root: e.target || u.$$.root };
  c && c(l.root);
  let f = false;
  if (l.ctx = n ? n(t, e.props || {}, (a, x, ...A) => {
    const j = A.length ? A[0] : x;
    return l.ctx && r(l.ctx[a], l.ctx[a] = j) && (!l.skip_bound && l.bound[a] && l.bound[a](j), f && lt(t, a)), x;
  }) : [], l.update(), f = true, g(l.before_update), l.fragment = i ? i(l.ctx) : false, e.target) {
    if (e.hydrate) {
      J();
      const a = Z(e.target);
      l.fragment && l.fragment.l(a), a.forEach(U);
    } else
      l.fragment && l.fragment.c();
    e.intro && rt(t.$$.fragment), ct(t, e.target, e.anchor, e.customElement), K(), D();
  }
  p(u);
}
class It {
  $destroy() {
    ut(this, 1), this.$destroy = $;
  }
  $on(e, n) {
    if (!O(n))
      return $;
    const i = this.$$.callbacks[e] || (this.$$.callbacks[e] = []);
    return i.push(n), () => {
      const r = i.indexOf(n);
      r !== -1 && i.splice(r, 1);
    };
  }
  $set(e) {
    this.$$set && !H(e) && (this.$$.skip_bound = true, this.$$set(e), this.$$.skip_bound = false);
  }
}
export {
  ct as A,
  ut as B,
  at as C,
  _t as D,
  dt as E,
  ft as F,
  W as G,
  $ as H,
  ot as I,
  X as J,
  bt as K,
  At as L,
  gt as M,
  yt as N,
  g as O,
  N as P,
  vt as Q,
  Nt as R,
  It as S,
  St as T,
  mt as a,
  ht as b,
  $t as c,
  Bt as d,
  pt as e,
  Ot as f,
  rt as g,
  U as h,
  qt as i,
  Ct as j,
  V as k,
  xt as l,
  Z as m,
  Y as n,
  kt as o,
  Et as p,
  S as q,
  et as r,
  st as s,
  Mt as t,
  wt as u,
  Lt as v,
  C as w,
  jt as x,
  Pt as y,
  Tt as z
};
