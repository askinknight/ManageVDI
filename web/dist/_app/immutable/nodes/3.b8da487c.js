import { S as _e, i as pe, s as ge, k as _, q as B, a as O, J as P, l as p, m as c, r as M, h as l, c as V, K as C, n as r, p as H, L as ae, M as Y, b as ve, G as t, N as U, H as ee, O as we, o as ke, y as ie, z as ce, A as ue, g as de, d as he, B as me } from "../chunks/index.bedba324.js";
import { u as fe, Q as be, I as ye, B as Ee, i as $e, g as Se, M as Te } from "../chunks/iron-remote-desktop-rdp.eb1cf847.js";
function xe(h) {
  let n, a, e, i, s, k, g, D, W, b, J, u, I, Q, N, o, d, v, q, y, F, K, E, L, R, f, $, x, Z, w, S, G;
  return { c() {
    n = _("div"), a = _("div"), e = _("div"), i = _("button"), s = B("Full Screen"), k = O(), g = _("button"), D = B("Ctrl+Alt+Del"), W = O(), b = _("button"), J = B(`Meta\r
                `), u = P("svg"), I = P("title"), Q = B("ionicons-v5_logos"), N = P("path"), o = P("path"), d = P("path"), v = P("path"), q = O(), y = _("button"), F = B("Toggle cursor kind"), K = O(), E = _("button"), L = B("Terminate Session"), R = O(), f = _("label"), $ = _("input"), x = B(`\r
                Unicode keyboard mode`), Z = O(), w = _("iron-remote-desktop"), this.h();
  }, l(z) {
    n = p(z, "DIV", { id: true, style: true });
    var T = c(n);
    a = p(T, "DIV", { class: true });
    var te = c(a);
    e = p(te, "DIV", { class: true });
    var m = c(e);
    i = p(m, "BUTTON", { class: true });
    var ne = c(i);
    s = M(ne, "Full Screen"), ne.forEach(l), k = V(m), g = p(m, "BUTTON", { class: true });
    var se = c(g);
    D = M(se, "Ctrl+Alt+Del"), se.forEach(l), W = V(m), b = p(m, "BUTTON", { class: true });
    var j = c(b);
    J = M(j, `Meta\r
                `), u = C(j, "svg", { xmlns: true, width: true, height: true, viewBox: true, class: true });
    var A = c(u);
    I = C(A, "title", {});
    var oe = c(I);
    Q = M(oe, "ionicons-v5_logos"), oe.forEach(l), N = C(A, "path", { d: true }), c(N).forEach(l), o = C(A, "path", { d: true }), c(o).forEach(l), d = C(A, "path", { d: true }), c(d).forEach(l), v = C(A, "path", { d: true }), c(v).forEach(l), A.forEach(l), j.forEach(l), q = V(m), y = p(m, "BUTTON", { class: true });
    var re = c(y);
    F = M(re, "Toggle cursor kind"), re.forEach(l), K = V(m), E = p(m, "BUTTON", { class: true });
    var le = c(E);
    L = M(le, "Terminate Session"), le.forEach(l), R = V(m), f = p(m, "LABEL", { style: true });
    var X = c(f);
    $ = p(X, "INPUT", { type: true }), x = M(X, `\r
                Unicode keyboard mode`), X.forEach(l), m.forEach(l), te.forEach(l), Z = V(T), w = p(T, "IRON-REMOTE-DESKTOP", { verbose: true, scale: true, flexcenter: true, module: true }), c(w).forEach(l), T.forEach(l), this.h();
  }, h() {
    r(i, "class", "svelte-7o71zs"), r(g, "class", "svelte-7o71zs"), r(N, "d", "M480,265H232V444l248,36V265Z"), r(o, "d", "M216,265H32V415l184,26.7V265Z"), r(d, "d", "M480,32,232,67.4V249H480V32Z"), r(v, "d", "M216,69.7,32,96V249H216V69.7Z"), r(u, "xmlns", "http://www.w3.org/2000/svg"), r(u, "width", "26"), r(u, "height", "26"), r(u, "viewBox", "0 0 512 512"), r(u, "class", "svelte-7o71zs"), r(b, "class", "svelte-7o71zs"), r(y, "class", "svelte-7o71zs"), r(E, "class", "svelte-7o71zs"), r($, "type", "checkbox"), H(f, "color", "white"), r(e, "class", "toolbar-container svelte-7o71zs"), r(a, "class", "tool-bar svelte-7o71zs"), ae(a, "hidden", !h[1]), Y(w, "verbose", "true"), Y(w, "scale", "fit"), Y(w, "flexcenter", "true"), Y(w, "module", Se), r(n, "id", "popup-screen"), H(n, "display", "flex"), H(n, "height", "100%"), H(n, "flex-direction", "column"), H(n, "background-color", "#2e2e2e"), H(n, "position", "relative");
  }, m(z, T) {
    ve(z, n, T), t(n, a), t(a, e), t(e, i), t(i, s), t(e, k), t(e, g), t(g, D), t(e, W), t(e, b), t(b, J), t(b, u), t(u, I), t(I, Q), t(u, N), t(u, o), t(u, d), t(u, v), t(e, q), t(e, y), t(y, F), t(e, K), t(e, E), t(E, L), t(e, R), t(e, f), t(f, $), t(f, x), t(n, Z), t(n, w), S || (G = [U(i, "click", h[4]), U(g, "click", h[5]), U(b, "click", h[6]), U(y, "click", h[7]), U(E, "click", h[8]), U($, "click", h[9]), U(n, "mousemove", h[10])], S = true);
  }, p(z, [T]) {
    T & 2 && ae(a, "hidden", !z[1]);
  }, i: ee, o: ee, d(z) {
    z && l(n), S = false, we(G);
  } };
}
function ze() {
  document.fullscreenElement ? document.exitFullscreen() : document.documentElement.requestFullscreen();
}
function Be(h, n, a) {
  let e, i = false, s = false;
  fe.subscribe((o) => {
    if (o != null) {
      a(0, e = o);
      const v = new URLSearchParams(window.location.search).get("data");
      if (v == null) {
        console.warn("No data found in query params");
        return;
      }
      const q = JSON.parse(atob(v)), { hostname: y, gatewayAddress: F, domain: K, username: E, password: L, authtoken: R, kdc_proxy_url: f, pcb: $, vmconnectId: x, vmconnectMode: Z, desktopSize: w } = q, S = e.configBuilder().withUsername(E).withPassword(L).withDestination(y).withProxyAddress(F).withServerDomain(K).withAuthToken(R).withDesktopSize(w).withExtension(be(true));
      typeof $ == "string" && $ !== "" && S.withExtension(ye($)), typeof x == "string" && x !== "" && S.withExtension(Ee(x, Z ?? "enhanced")), typeof f == "string" && f !== "" && S.withExtension($e(f));
      const G = S.build();
      e.connect(G).then(() => {
        e.setVisibility(true), window.onresize = k;
      });
    }
  });
  function k() {
    const o = window.innerWidth, d = window.innerHeight;
    e.resize(o, d);
  }
  function g(o) {
    if (o.target == null)
      return;
    const d = o.target;
    d != null && e.setKeyboardUnicodeMode(d.checked);
  }
  function D() {
    i ? e.setCursorStyleOverride(null) : e.setCursorStyleOverride('url("crosshair.png") 7 7, default'), i = !i;
  }
  return ke(async () => {
    const o = document.querySelector("iron-remote-desktop");
    if (o == null)
      throw "`iron-remote-desktop` element not found";
    o.addEventListener("ready", (d) => {
      const v = d;
      fe.set(v.detail.irgUserInteraction);
    });
  }), [e, s, g, D, () => ze(), () => e.ctrlAltDel(), () => e.metaKey(), () => D(), () => e.shutdown(), (o) => g(o), (o) => {
    a(1, s = o.clientY < 100);
  }];
}
class Me extends _e {
  constructor(n) {
    super(), pe(this, n, Be, xe, ge, {});
  }
}
function Ue(h) {
  let n, a, e, i;
  return n = new Me({}), e = new Te({}), { c() {
    ie(n.$$.fragment), a = O(), ie(e.$$.fragment);
  }, l(s) {
    ce(n.$$.fragment, s), a = V(s), ce(e.$$.fragment, s);
  }, m(s, k) {
    ue(n, s, k), ve(s, a, k), ue(e, s, k), i = true;
  }, p: ee, i(s) {
    i || (de(n.$$.fragment, s), de(e.$$.fragment, s), i = true);
  }, o(s) {
    he(n.$$.fragment, s), he(e.$$.fragment, s), i = false;
  }, d(s) {
    me(n, s), s && l(a), me(e, s);
  } };
}
class De extends _e {
  constructor(n) {
    super(), pe(this, n, null, Ue, ge, {});
  }
}
export {
  De as component
};
