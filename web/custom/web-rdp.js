import "../iron-remote-desktop/iron-remote-desktop.js";
import * as RdpModule from "../iron-remote-desktop-rdp/iron-remote-desktop-rdp.js";

const byId = (id) => document.getElementById(id);
const desktopView = byId("desktop-view");
const loginForm = byId("login-form");
const loginButton = byId("login-button");
const loginError = byId("login-error");
const screen = byId("remote-screen");
const status = byId("connection-status");
const message = byId("message");
const transferPanel = byId("transfer-panel");
const fileList = byId("remote-files");
const filePicker = byId("file-picker");
const sessionChannel = new URLSearchParams(location.search).get("session");
const toolbar = byId("toolbar");
const toolbarDragHandle = byId("toolbar-drag-handle");
const toolbarPinButton = byId("toolbar-pin-button");
const toolbarCollapseButton = byId("toolbar-collapse-button");
const toolbarTab = byId("toolbar-tab");

let remoteDesktop;
let interaction;
let fileTransfer;
let remoteFiles = [];
let resizeObserver;
let resizeTimer;
let lastSize = { width: 0, height: 0 };
let messageTimer;
let moduleReady;
const pendingSessions = new Map();

function getBasePath() {
  return location.pathname.replace(/\/[^/]*$/, "");
}

window.addEventListener("message", (event) => {
  const data = event.data;
  if (event.origin !== location.origin || data?.type !== "webrdp-ready") return;
  const pending = pendingSessions.get(data.channel);
  if (!pending || event.source !== pending.popup) return;
  clearTimeout(pending.timeout);
  pendingSessions.delete(data.channel);
  pending.popup.postMessage({
    type: "webrdp-login",
    channel: data.channel,
    username: pending.username,
    password: pending.password,
    token: pending.token,
  }, location.origin);
  loginError.textContent = "Remote desktop opened in a new tab.";
  loginError.classList.remove("error");
  loginError.classList.add("success");
  loginError.hidden = false;
});

function notify(text, isError = false) {
  message.textContent = text;
  message.dataset.error = String(isError);
  message.hidden = false;
  clearTimeout(messageTimer);
  messageTimer = setTimeout(() => { message.hidden = true; }, 5000);
}

function setConnected(connected) {
  for (const id of ["upload-button", "send-windows-key", "ctrl-alt-del", "disconnect-button"]) {
    const el = byId(id);
    if (el) el.disabled = !connected;
  }
}

/* ------------------------------------------------------------------ */
/* Dynamic resolution: remote size follows the browser viewport       */
/* ------------------------------------------------------------------ */

function viewportSize() {
  const rect = screen.getBoundingClientRect();
  // RDP prefers even dimensions; Display Control minimum is 200.
  return {
    width: Math.max(200, Math.floor(rect.width / 2) * 2),
    height: Math.max(200, Math.floor(rect.height / 2) * 2),
  };
}

function resizeRemoteDesktop(force = false) {
  if (!interaction || !desktopView) return;
  const { width, height } = viewportSize();
  if (!force && width === lastSize.width && height === lastSize.height) return;
  lastSize = { width, height };
  interaction.resize(width, height);
}

function scheduleResize() {
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => resizeRemoteDesktop(), 150);
}

/* ------------------------------------------------------------------ */
/* Focus + keyboard lock (top-level so connect() can use them)        */
/* ------------------------------------------------------------------ */

function focusRdp() {
  if (!remoteDesktop) return;
  window.focus();
  const canvas = remoteDesktop.shadowRoot?.querySelector("canvas");
  if (canvas) {
    if (canvas.tabIndex < 0) canvas.tabIndex = 0;
    canvas.focus({ preventScroll: true });
  } else {
    remoteDesktop.focus({ preventScroll: true });
  }
}

function focusRdpSoon() {
  focusRdp();
  requestAnimationFrame(focusRdp);
  setTimeout(focusRdp, 100);
  setTimeout(focusRdp, 500); // canvas may not be rendered yet
}

function isRdpFocused() {
  if (!interaction || !remoteDesktop) return false;
  const active = document.activeElement;
  if (active && (active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.tagName === "SELECT")) {
    return false;
  }
  if (active && active.closest && active.closest(".toolbar")) {
    return false;
  }
  return true;
}

async function requestKeyboardLock() {
  if (!navigator.keyboard || typeof navigator.keyboard.lock !== "function") return;
  if (!document.fullscreenElement) return;
  try {
    await navigator.keyboard.lock([
      "MetaLeft",
      "MetaRight",
      "Escape",
      "AltLeft",
      "AltRight",
      "Tab",
      "KeyW",
      "KeyN",
      "KeyT",
    ]);
  } catch (err) {
    try {
      await navigator.keyboard.lock();
    } catch (fallbackErr) {
      console.warn("Keyboard lock failed:", fallbackErr);
    }
  }
}

function releaseKeyboardLock() {
  if (!navigator.keyboard || typeof navigator.keyboard.unlock !== "function") return;
  try {
    navigator.keyboard.unlock();
  } catch (err) { }
}

/* ------------------------------------------------------------------ */

function splitUsername(value) {
  const separator = Math.max(value.indexOf("\\"), value.indexOf("/"));
  if (separator > 0) {
    return { username: value.slice(separator + 1), domain: value.slice(0, separator) };
  }
  return { username: value, domain: "" };
}

function describeConnectError(error) {
  const details = [];
  let backtrace;
  let messageText = error?.message;
  if (!messageText) {
    if (typeof error === "string") {
      messageText = error;
    } else if (error !== null && typeof error === "object") {
      try {
        messageText = JSON.stringify(error);
      } catch {
        messageText = String(error);
      }
    } else {
      messageText = String(error);
    }
  }
  try {
    if (typeof error?.kind === "function") details.push(`kind=${error.kind()}`);
    if (typeof error?.rdcleanpathDetails === "function") {
      const cleanPath = error.rdcleanpathDetails();
      if (cleanPath) {
        for (const key of ["errorCode", "httpStatusCode", "wsaErrorCode", "tlsAlertCode"]) {
          const value = cleanPath[key];
          if (value !== undefined) details.push(`${key}=${value}`);
        }
        cleanPath.free?.();
      }
    }
    if (typeof error?.backtrace === "function") backtrace = error.backtrace();
  } catch (diagnosticError) {
    console.error("Could not read the RDP connection error details:", diagnosticError);
  } finally {
    try {
      error?.free?.();
    } catch (freeError) {
      console.error("Could not release the RDP connection error:", freeError);
    }
  }

  if (backtrace) details.push(backtrace);
  return details.length ? `${messageText} (${details.join("; ")})` : messageText;
}

function formatBytes(bytes) {
  if (!bytes) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / 1024 ** index).toFixed(index ? 1 : 0)} ${units[index]}`;
}

function saveFile(blob, name) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

function renderRemoteFiles() {
  fileList.replaceChildren();
  transferPanel.hidden = remoteFiles.length === 0;
  remoteFiles.forEach((file, index) => {
    const row = document.createElement("div");
    row.className = "remote-file";
    const label = document.createElement("span");
    label.textContent = `${file.path ? `${file.path}\\` : ""}${file.name} - ${formatBytes(file.size)}`;
    const download = document.createElement("button");
    download.type = "button";
    download.textContent = "Download";
    download.addEventListener("click", async () => {
      download.disabled = true;
      try {
        const { completion } = fileTransfer.downloadFile(file, index);
        saveFile(await completion, file.name);
        notify(`Downloaded ${file.name}`);
      } catch (error) {
        notify(`Could not download ${file.name}: ${error.message}`, true);
      } finally {
        download.disabled = false;
      }
    });
    row.append(label, download);
    fileList.append(row);
  });
}

function attachFileTransfer() {
  fileTransfer = new RdpModule.RdpFileTransferProvider();
  fileTransfer.on("files-available", (files) => {
    if (!Array.isArray(files)) {
      console.error("RDP file-transfer provider returned an invalid file list:", files);
      notify("The remote sent an invalid clipboard file list.", true);
      return;
    }
    remoteFiles = files;
    renderRemoteFiles();
    if (files.length) notify(`${files.length} remote file${files.length === 1 ? "" : "s"} available to download`);
  });
  fileTransfer.on("upload-complete", (file) => notify(`Uploaded ${file.name}`));
  fileTransfer.on("error", (error) => notify(error.message, true));
  fileTransfer.on("download-progress", (progress) => {
    status.textContent = `Downloading ${progress.fileName}: ${progress.percentage}%`;
  });
  fileTransfer.on("upload-progress", (progress) => {
    status.textContent = `Uploading ${progress.fileName}: ${progress.percentage}%`;
  });
  interaction.enableFileTransfer(fileTransfer);
}

async function connect(username, password, token) {
  if (!moduleReady) {
    moduleReady = RdpModule.init("error").catch((error) => {
      moduleReady = undefined;
      throw error;
    });
  }
  await moduleReady;
  remoteDesktop = document.createElement("iron-remote-desktop");
  remoteDesktop.setAttribute("verbose", "false");
  remoteDesktop.setAttribute("scale", "fit");
  remoteDesktop.setAttribute("flexcenter", "true");
  remoteDesktop.setAttribute("tabindex", "0");
  remoteDesktop.style.outline = "none";
  remoteDesktop.module = RdpModule.Backend;
  remoteDesktop.addEventListener("ready", async (event) => {
    let phase = "initializing the remote desktop";
    try {
      if (!event.detail?.irgUserInteraction) {
        throw new Error("The RDP client did not provide its interaction API.");
      }
      interaction = event.detail.irgUserInteraction;
      interaction.setKeyboardUnicodeMode(true);
      interaction.setEnableClipboard(true);
      interaction.setEnableAutoClipboard(true);
      attachFileTransfer();
      const size = viewportSize();
      lastSize = size;
      const credentials = splitUsername(username);
      const basePath = getBasePath();
      // When opening the host's own web RDP (not via /node/ proxy), the RDP
      // server runs on this same gateway machine, so dial loopback. Dialing
      // location.hostname:3389 would fail when the host only exposes port 443
      // publicly (no hairpin / no 3389 on the public interface).
      const destination = "127.0.0.1:3389";
      const config = interaction.configBuilder()
        .withUsername(credentials.username)
        .withPassword(password)
        .withDestination(destination)
        .withProxyAddress(`wss://${location.host}${basePath}/jet/rdp`)
        .withAuthToken(token)
        .withDesktopSize(size)
        .withExtension(RdpModule.enableCredssp(true))
        .withExtension(RdpModule.displayControl(true));
      if (credentials.domain) config.withServerDomain(credentials.domain);
      const builtConfig = config.build();
      phase = "connecting to the RDP server";
      const session = await interaction.connect(builtConfig);
      const running = session.run();
      phase = "starting the desktop session";
      interaction.setVisibility(true);
      status.textContent = `Connected as ${username}`;
      setConnected(true);
      requestKeyboardLock();
      focusRdpSoon();
      resizeObserver = new ResizeObserver(scheduleResize);
      resizeObserver.observe(screen);
      window.addEventListener("resize", scheduleResize);
      document.addEventListener("fullscreenchange", scheduleResize);
      resizeRemoteDesktop(true);
      running.then((termination) => {
        if (!interaction) return;
        releaseKeyboardLock();
        const reason = termination.reason();
        status.textContent = reason ? `Disconnected: ${reason}` : "Disconnected";
        setConnected(false);
        byId("disconnect-button").disabled = false;
        notify(reason ? `Remote desktop disconnected: ${reason}` : "Remote desktop disconnected");
      }).catch((error) => {
        if (!interaction) return;
        releaseKeyboardLock();
        status.textContent = "Connection lost";
        setConnected(false);
        byId("disconnect-button").disabled = false;
        notify(`Remote desktop stopped: ${describeConnectError(error)}`, true);
      });
    } catch (error) {
      releaseKeyboardLock();
      resizeObserver?.disconnect();
      window.removeEventListener("resize", scheduleResize);
      document.removeEventListener("fullscreenchange", scheduleResize);
      try {
        interaction?.shutdown();
      } catch (shutdownError) {
        console.error("Failed to shut down the RDP client after a connection error:", shutdownError);
      }
      fileTransfer?.dispose();
      fileTransfer = undefined;
      remoteDesktop?.remove();
      console.error(`Web RDP failed while ${phase}:`, error);
      status.textContent = "Connection failed";
      notify(`Could not connect while ${phase}: ${describeConnectError(error)}`, true);
      setConnected(false);
    }
  }, { once: true });
  screen.replaceChildren(remoteDesktop);
}

async function submitLogin(event) {
  event.preventDefault();
  loginError.hidden = true;
  loginError.classList.remove("success");
  loginError.classList.add("error");
  loginButton.disabled = true;
  loginButton.textContent = "Signing in...";
  const popup = window.open("about:blank", "_blank");
  if (!popup) {
    loginError.textContent = "Allow pop-ups for this site to open the remote desktop in a new tab.";
    loginError.hidden = false;
    loginButton.disabled = false;
    loginButton.textContent = "Connect";
    return;
  }
  const username = byId("username").value.trim();
  const passwordInput = byId("password");
  const password = passwordInput.value;
  const basePath = getBasePath();
  try {
    const response = await fetch(`${basePath}/jet/login`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      cache: "no-store",
      body: JSON.stringify({ username, password }),
    });
    if (!response.ok) {
      if (response.status === 401) throw new Error("Username or password is incorrect.");
      throw new Error(`Sign-in failed (${response.status}): ${await response.text()}`);
    }
    const result = await response.json();
    if (typeof result.token !== "string" || result.token.length === 0) {
      throw new Error("Sign-in response did not contain a connection token.");
    }
    const channel = crypto.randomUUID();
    const timeout = setTimeout(() => {
      pendingSessions.delete(channel);
      popup.close();
      loginError.textContent = "The remote desktop tab did not finish loading. Try again.";
      loginError.hidden = false;
    }, 30_000);
    pendingSessions.set(channel, { popup, username, password, token: result.token, timeout });
    popup.location.replace(`${location.origin}${basePath}/session.html?session=${encodeURIComponent(channel)}`);
  } catch (error) {
    loginError.textContent = error.message || "Sign-in failed.";
    loginError.hidden = false;
    popup.close();
  } finally {
    passwordInput.value = "";
    loginButton.disabled = false;
    loginButton.textContent = "Connect";
  }
}

if (desktopView) {
  window.addEventListener("message", (event) => {
    const data = event.data;
    if (event.source !== window.opener || event.origin !== location.origin ||
      data?.type !== "webrdp-login" || data.channel !== sessionChannel) return;
    history.replaceState(null, "", location.pathname);
    connect(data.username, data.password, data.token).catch((error) => {
      status.textContent = "Connection failed";
      notify(`Could not start remote desktop: ${describeConnectError(error)}`, true);
    });
  });

  const savedAuth = sessionStorage.getItem("webrdp_auth");
  if (savedAuth) {
    try {
      const auth = JSON.parse(savedAuth);
      sessionStorage.removeItem("webrdp_auth");
      if (auth.username && auth.token) {
        connect(auth.username, auth.password || "", auth.token).catch((error) => {
          status.textContent = "Connection failed";
          notify(`Could not start remote desktop: ${describeConnectError(error)}`, true);
        });
      }
    } catch (e) {
      console.error("Invalid saved auth:", e);
    }
  } else if (!sessionChannel) {
    status.textContent = "Sign in from the Inet VDI portal";
    setConnected(false);
  } else if (!window.opener) {
    status.textContent = "Open a session from the sign-in page";
    setConnected(false);
  } else {
    window.opener.postMessage({ type: "webrdp-ready", channel: sessionChannel }, location.origin);
  }
}
if (loginForm) loginForm.addEventListener("submit", submitLogin);

if (desktopView) {
  byId("upload-button").addEventListener("click", () => filePicker.click());
  filePicker.addEventListener("change", async () => {
    const files = Array.from(filePicker.files || []);
    filePicker.value = "";
    if (!files.length) return;
    try {
      notify("Files are ready. Paste them into a folder on the remote desktop.");
      await fileTransfer.uploadFiles(files).completion;
      notify(`Uploaded ${files.length} file${files.length === 1 ? "" : "s"}`);
    } catch (error) {
      notify(`Upload failed: ${error.message}`, true);
    }
  });

  screen.addEventListener("dragover", (event) => {
    if (fileTransfer) fileTransfer.handleDragOver(event);
  });
  screen.addEventListener("drop", async (event) => {
    if (!fileTransfer) return;
    event.preventDefault();
    try {
      const files = await fileTransfer.handleDrop(event);
      if (files.length) {
        notify("Files are ready. Paste them into a folder on the remote desktop.");
        await fileTransfer.uploadFiles(files).completion;
      }
    } catch (error) {
      notify(`Upload failed: ${error.message}`, true);
    }
  });

  document.addEventListener("fullscreenchange", async () => {
    if (document.fullscreenElement) {
      await requestKeyboardLock();
      focusRdpSoon();
    } else {
      releaseKeyboardLock();
    }
  });

  screen?.addEventListener("pointerdown", () => {
    if (document.fullscreenElement) {
      requestKeyboardLock();
    }
    focusRdp();
  });
  screen?.addEventListener("mousedown", focusRdp);
  screen?.addEventListener("click", focusRdp);
  document.getElementById("workspace")?.addEventListener("pointerdown", focusRdp);
  desktopView?.addEventListener("pointerdown", (e) => {
    if (!e.target.closest(".toolbar")) {
      focusRdp();
    }
  });
  window.addEventListener("focus", () => {
    focusRdp();
    if (document.fullscreenElement) {
      requestKeyboardLock();
    }
  });

  // After clicking any toolbar button, give focus back to the remote screen
  toolbar?.addEventListener("click", (e) => {
    if (e.target.closest("button")) setTimeout(focusRdp, 0);
  });

  window.addEventListener("keydown", (event) => {
    if (!isRdpFocused()) return;

    // Intercept Windows/Meta key so it doesn't trigger client Start Menu or client OS actions,
    // and directly trigger the Windows key in the remote RDP desktop!
    if (event.key === "Meta" || event.code === "MetaLeft" || event.code === "MetaRight") {
      event.preventDefault();
      event.stopPropagation();
      focusRdp();
      interaction?.metaKey();
      if (!document.fullscreenElement) {
        notify("Tip: กดปุ่ม 'Full screen' บนแถบด้านบน เพื่อล็อกปุ่ม Windows ไม่ให้เด้งที่เครื่องของคุณ");
      }
      return;
    }

    // Ensure canvas/element is focused so iron-remote-desktop sends the key
    focusRdp();

    // F11 toggles Fullscreen with keyboard lock
    if (event.code === "F11") {
      event.preventDefault();
      byId("fullscreen-button")?.click();
      return;
    }

    // Intercept browser shortcuts that close tabs, reload, print, search, etc.
    if (event.ctrlKey || event.metaKey) {
      const interceptedCodes = [
        "KeyW", "KeyT", "KeyN", "KeyR", "KeyS", "KeyP", "KeyF", "KeyH", "KeyJ", "KeyD", "KeyU", "KeyO",
      ];
      if (interceptedCodes.includes(event.code)) {
        event.preventDefault();
      }
    }

    // Intercept function keys
    if (event.code === "F5" || event.code === "F1" || event.code === "F3" || event.code === "F11") {
      event.preventDefault();
    }

    // Intercept Alt+Arrow browser history navigation
    if (event.altKey && (event.code === "ArrowLeft" || event.code === "ArrowRight")) {
      event.preventDefault();
    }

    // Prevent Tab from shifting focus out of canvas into browser UI
    if (event.code === "Tab" && !event.altKey && !event.ctrlKey) {
      event.preventDefault();
    }

    // Prevent browser context menu from ContextMenu key
    if (event.code === "ContextMenu") {
      event.preventDefault();
    }
  }, { capture: true });

  window.addEventListener("keyup", (event) => {
    if (!isRdpFocused()) return;

    if (event.key === "Meta" || event.code === "MetaLeft" || event.code === "MetaRight") {
      event.preventDefault();
      event.stopPropagation();
      focusRdp();
      return;
    }
  }, { capture: true });

  // Toolbar floating, dragging, auto-hide & collapse
  let isPinned = localStorage.getItem("webrdp-toolbar-pinned") === "true";
  let hideTimeout = null;
  let isDragging = false;
  let dragStartX = 0;
  let dragStartLeft = 0;

  function setPinned(pinned) {
    isPinned = pinned;
    if (toolbarPinButton) {
      toolbarPinButton.setAttribute("aria-pressed", String(pinned));
      toolbarPinButton.title = pinned ? "Unpin (Auto-hide)" : "Pin connection bar";
    }
    localStorage.setItem("webrdp-toolbar-pinned", String(pinned));
    if (pinned) {
      showToolbar();
    } else {
      scheduleHide();
    }
  }

  function showToolbar() {
    clearTimeout(hideTimeout);
    toolbar?.classList.remove("collapsed");
  }

  function scheduleHide() {
    if (isPinned) return;
    clearTimeout(hideTimeout);
    hideTimeout = setTimeout(() => {
      toolbar?.classList.add("collapsed");
    }, 1200);
  }

  function clampToolbarLeft(left) {
    if (!toolbar) return 0;
    const maxLeft = Math.max(8, window.innerWidth - toolbar.offsetWidth - 8);
    return Math.max(8, Math.min(maxLeft, left));
  }

  function updateToolbarPosition(left, save = true) {
    if (!toolbar) return;
    const clamped = clampToolbarLeft(left);
    toolbar.style.left = `${clamped}px`;
    if (save) {
      const maxLeft = Math.max(1, window.innerWidth - toolbar.offsetWidth - 16);
      const ratio = (clamped - 8) / maxLeft;
      localStorage.setItem("webrdp-toolbar-x-ratio", String(Math.max(0, Math.min(1, ratio))));
    }
  }

  function restoreToolbarPosition() {
    if (!toolbar) return;
    const savedRatio = localStorage.getItem("webrdp-toolbar-x-ratio");
    let targetLeft;
    if (savedRatio !== null) {
      const ratio = parseFloat(savedRatio);
      const maxLeft = Math.max(8, window.innerWidth - toolbar.offsetWidth - 8);
      targetLeft = 8 + ratio * (maxLeft - 8);
    } else {
      targetLeft = Math.round((window.innerWidth - toolbar.offsetWidth) / 2);
    }
    updateToolbarPosition(targetLeft, false);
  }

  function onDragStart(e) {
    if (e.target.closest("button, a, input, select")) return;
    isDragging = true;
    dragStartX = e.clientX;
    dragStartLeft = toolbar.offsetLeft;
    toolbar.classList.add("is-dragging");
    try {
      toolbar.setPointerCapture?.(e.pointerId);
    } catch { }
  }

  function onDragMove(e) {
    if (!isDragging) return;
    const deltaX = e.clientX - dragStartX;
    updateToolbarPosition(dragStartLeft + deltaX, false);
  }

  function onDragEnd(e) {
    if (!isDragging) return;
    isDragging = false;
    toolbar.classList.remove("is-dragging");
    try {
      toolbar.releasePointerCapture?.(e.pointerId);
    } catch { }
    updateToolbarPosition(toolbar.offsetLeft, true);
  }

  if (toolbar) {
    restoreToolbarPosition();
    setPinned(isPinned);

    toolbarDragHandle?.addEventListener("pointerdown", onDragStart);
    toolbarTab?.addEventListener("pointerdown", onDragStart);
    toolbar.addEventListener("pointerdown", onDragStart);
    toolbar.addEventListener("pointermove", onDragMove);
    toolbar.addEventListener("pointerup", onDragEnd);
    toolbar.addEventListener("pointercancel", onDragEnd);

    toolbar.addEventListener("pointerenter", showToolbar);
    toolbar.addEventListener("pointerleave", scheduleHide);

    toolbarPinButton?.addEventListener("click", () => setPinned(!isPinned));
    toolbarCollapseButton?.addEventListener("click", () => {
      clearTimeout(hideTimeout);
      toolbar.classList.add("collapsed");
    });
    toolbarTab?.addEventListener("click", showToolbar);
    toolbarTab?.addEventListener("pointerenter", showToolbar);

    window.addEventListener("pointermove", (e) => {
      if (isPinned) return;
      if (e.clientY <= 8) {
        showToolbar();
      }
    });

    window.addEventListener("resize", () => {
      restoreToolbarPosition();
    });
  }

  byId("send-windows-key")?.addEventListener("click", () => {
    interaction?.metaKey();
    focusRdp();
  });
  byId("ctrl-alt-del")?.addEventListener("click", () => {
    interaction?.ctrlAltDel();
    focusRdp();
  });
  byId("fullscreen-button")?.addEventListener("click", async () => {
    try {
      if (document.fullscreenElement) {
        await document.exitFullscreen();
      } else {
        if (document.documentElement.requestFullscreen) {
          await document.documentElement.requestFullscreen();
        } else if (desktopView?.requestFullscreen) {
          await desktopView.requestFullscreen();
        }
        await requestKeyboardLock();
        focusRdpSoon();
      }
    } catch (error) {
      notify(`Could not toggle full screen: ${error.message}`, true);
    }
  });
  byId("disconnect-button")?.addEventListener("click", () => {
    releaseKeyboardLock();
    clearTimeout(resizeTimer);
    resizeObserver?.disconnect();
    window.removeEventListener("resize", scheduleResize);
    document.removeEventListener("fullscreenchange", scheduleResize);
    interaction?.shutdown();
    fileTransfer?.dispose();
    setConnected(false);
    status.textContent = "Disconnected";
    screen.replaceChildren();
    interaction = undefined;
    remoteDesktop = undefined;
    fileTransfer = undefined;
    remoteFiles = [];
    window.close();
    setTimeout(() => {
      window.location.assign(`${getBasePath() || ""}/`);
    }, 100);
  });
  byId("close-transfers")?.addEventListener("click", () => { transferPanel.hidden = true; });
}