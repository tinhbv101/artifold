"use strict";

(() => {
  const ext = globalThis.browser ?? globalThis.chrome;
  const { originOf, hostPattern, request } = globalThis.ArtifoldLib;
  const form = document.getElementById("form");
  const originInput = document.getElementById("origin");
  const keyInput = document.getElementById("key");
  const status = document.getElementById("status");

  const say = (text, error = false) => {
    status.textContent = text;
    status.classList.toggle("error", error);
  };

  ext.storage.local.get(["origin", "key"]).then((s) => {
    originInput.value = s.origin || "";
    keyInput.value = s.key || "";
  });

  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const origin = originOf(originInput.value);
    const key = keyInput.value.trim();
    if (!origin) return say("Địa chỉ phải bắt đầu bằng https:// hoặc http://", true);
    if (!key) return say("Hãy dán khoá API", true);
    const granted = ext.permissions.request({ origins: [hostPattern(origin)] });
    say("Đang kiểm tra…");
    granted.then(async (ok) => {
      if (!ok) return say("Cần cho phép truy cập " + origin + " để lưu trang", true);
      const me = await request({ origin, key }, "/api/v1/clips/whoami");
      await ext.storage.local.set({ origin, key });
      originInput.value = origin;
      say("Đã kết nối với tài khoản " + me.email);
    }).catch((err) => say(err.message || "Không kết nối được", true));
  });

  document.getElementById("forget").addEventListener("click", async () => {
    const { origin } = await ext.storage.local.get("origin");
    await ext.storage.local.remove(["origin", "key"]);
    if (origin) await ext.permissions.remove({ origins: [hostPattern(origin)] });
    originInput.value = "";
    keyInput.value = "";
    say("Đã xoá kết nối");
  });
})();
