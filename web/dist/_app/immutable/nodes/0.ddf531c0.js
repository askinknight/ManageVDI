import { S as l, i as r, s as i, C as u, D as _, E as f, F as c, g as p, d } from "../chunks/index.bedba324.js";
const m = true, $ = false, S = Object.freeze(Object.defineProperty({ __proto__: null, prerender: m, ssr: $ }, Symbol.toStringTag, { value: "Module" }));
function g(n) {
  let s;
  const a = n[1].default, t = u(a, n, n[0], null);
  return { c() {
    t && t.c();
  }, l(e) {
    t && t.l(e);
  }, m(e, o) {
    t && t.m(e, o), s = true;
  }, p(e, [o]) {
    t && t.p && (!s || o & 1) && _(t, a, e, e[0], s ? c(a, e[0], o, null) : f(e[0]), null);
  }, i(e) {
    s || (p(t, e), s = true);
  }, o(e) {
    d(t, e), s = false;
  }, d(e) {
    t && t.d(e);
  } };
}
function b(n, s, a) {
  let { $$slots: t = {}, $$scope: e } = s;
  return n.$$set = (o) => {
    "$$scope" in o && a(0, e = o.$$scope);
  }, [e, t];
}
class v extends l {
  constructor(s) {
    super(), r(this, s, b, g, i, {});
  }
}
export {
  v as component,
  S as universal
};
