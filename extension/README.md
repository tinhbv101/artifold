# Lưu vào Artifold

Browser extension (Manifest V3, plain JavaScript, no dependencies) that saves the current page, the
selected text or a screenshot of the visible tab into a new Artifold document or an existing
document or whiteboard.

## Build

```sh
./scripts/build-extension.sh
```

This writes `extension/dist/artifold-chromium.zip` and `extension/dist/artifold-firefox.zip`
(and the unpacked folders `extension/dist/chromium` and `extension/dist/firefox`). The Firefox
manifest is generated from `extension/manifest.json` with a `browser_specific_settings.gecko` block
(Firefox 128 or later). The extension is not published to any store.

## Install unpacked

Chrome or Edge:

1. Run the build script.
2. Open `chrome://extensions` (Edge: `edge://extensions`) and turn on Developer mode.
3. Click "Load unpacked" and choose `extension/dist/chromium`.

Firefox:

1. Run the build script.
2. Open `about:debugging#/runtime/this-firefox`.
3. Click "Load Temporary Add-on…" and choose `extension/dist/firefox/manifest.json`.
   Temporary add-ons are removed when Firefox restarts.

## Set up

1. In Artifold, open Settings and create an API key with the scope "Chỉ tiện ích Lưu vào Artifold" (`clips`):
   such a key works only on `/api/v1/clips*` and is refused by MCP and every other API route. A `full` key also
   works but gives the extension far more access than it needs; a `read` key cannot save. The address must be https (plain http is
   accepted only for `localhost` and `127.0.0.1`).
2. Open the extension's options page, enter the Artifold address and the key, and click
   "Lưu và kiểm tra". The browser asks for access to that one address; the key is checked with
   `GET /api/v1/clips/whoami` and kept in the extension's local storage.
3. "Xoá kết nối" removes the key and the address permission.

## Use

Click the toolbar button, pick "Tài liệu mới" or search for an existing document or whiteboard you
can edit, then:

- "Lưu trang": readable content of the page (main/article), extracted in the tab.
- "Lưu đoạn chọn": the current selection.
- "Chụp màn hình": the visible part of the tab, as PNG or a smaller JPEG so it fits 200 KB.

Whiteboards take screenshots only.

## What is sent

Extraction runs in the tab. Scripts, styles, forms, navigation, hidden parts and embedded media
are dropped; headings, paragraphs, lists, quotes, code and table rows are kept as Markdown with the
page text escaped. Links keep only http, https and mailto targets; images become links to their
absolute http(s) URLs. The server (`POST /api/v1/clips`, API key only) turns that Markdown into
document blocks, never fetches a remote URL, and accepts only PNG or JPEG data images up to 200 KB.

## Permissions

`activeTab`, `storage` and `scripting`, plus host access to the one Artifold address you set,
requested on the options page. No remote code; extension pages run under a strict CSP.

## Tests

```sh
node --test extension/test/
```
