"use strict";

globalThis.ArtifoldLib = (() => {
  const MAX_IMAGE_CHARS = 200 * 1024;
  const SCALES = [1, 0.75, 0.5, 0.35, 0.25];
  const QUALITIES = [0.85, 0.7, 0.55, 0.4];

  function originOf(input) {
    try {
      const u = new URL(String(input).trim());
      const local = u.hostname === "localhost" || u.hostname === "127.0.0.1";
      if ((u.protocol !== "https:" && !(u.protocol === "http:" && local)) || u.username || u.password) return null;
      return u.origin;
    } catch {
      return null;
    }
  }

  async function fitImage(encode) {
    const steps = [{ type: "image/png", scale: 1, quality: 1 }];
    for (const scale of SCALES) for (const quality of QUALITIES) steps.push({ type: "image/jpeg", scale, quality });
    for (const step of steps) {
      const url = await encode(step);
      if (url && url.length <= MAX_IMAGE_CHARS) return url;
    }
    return null;
  }

  function hostPattern(origin) {
    const u = new URL(origin);
    return u.protocol + "//" + u.hostname + "/*";
  }

  function safeResultURL(origin, url) {
    try {
      const u = new URL(url);
      return u.origin === origin ? u.href : null;
    } catch {
      return null;
    }
  }

  async function request(settings, path, init = {}) {
    const res = await fetch(settings.origin + path, {
      ...init,
      credentials: "omit",
      headers: { ...init.headers, Authorization: "Bearer " + settings.key, "Content-Type": "application/json" },
    });
    const body = await res.json().catch(() => ({}));
    if (!res.ok) {
      const reason = res.status === 401 ? "Khoá API không hợp lệ hoặc đã bị thu hồi" : body.error || "Máy chủ trả lỗi " + res.status;
      throw new Error(reason);
    }
    return body;
  }

  return { originOf, hostPattern, fitImage, safeResultURL, request, MAX_IMAGE_CHARS };
})();
