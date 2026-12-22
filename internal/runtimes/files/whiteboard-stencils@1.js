window.Whiteboard.register((api) => {
  const loc = (s, ...a) => String(globalThis.TP_I18N?.[s] ?? s).replace(/\{(\d+)\}/g, (m, i) => (i < a.length ? a[i] : m));
  const ICON = 24, STEM_TOL = 6;

  const ARCH = [
    ['server', loc('Máy chủ'), 'Server', 'M5 3h14v18H5z', 'M5 9h14M5 15h14M8 6h.01M8 12h.01M8 18h.01'],
    ['database', loc('Cơ sở dữ liệu'), 'Database', 'M4 5c0-1.7 3.6-3 8-3s8 1.3 8 3v14c0 1.7-3.6 3-8 3s-8-1.3-8-3z',
      'M4 5c0 1.7 3.6 3 8 3s8-1.3 8-3M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3'],
    ['queue', loc('Hàng đợi'), 'Queue', 'M2 7h20v10H2z', 'M7 7v10M12 7v10M17 7v10'],
    ['cache', loc('Bộ nhớ đệm'), 'Cache', 'M13 2L4 14h7l-1 8 9-12h-7z', ''],
    ['loadbalancer', loc('Cân bằng tải'), 'Load balancer', 'M4 9h16v6H4z', 'M12 2v7M10 4l2-2 2 2M7 15l-3 6M12 15v6M17 15l3 6'],
    ['firewall', loc('Tường lửa'), 'Firewall', 'M3 5h18v14H3z',
      'M3 9.7h18M3 14.3h18M9 5v4.7M15 5v4.7M6 9.7v4.6M12 9.7v4.6M18 9.7v4.6M9 14.3V19M15 14.3V19'],
    ['user', loc('Người dùng'), 'User', 'M12 3a4 4 0 1 0 0 8a4 4 0 1 0 0-8zM4 21c0-4.4 3.6-7 8-7s8 2.6 8 7z', ''],
    ['mobile', loc('Điện thoại'), 'Mobile', 'M7 2h10a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H7a1 1 0 0 1-1-1V3a1 1 0 0 1 1-1z', 'M10 19h4'],
    ['browser', loc('Trình duyệt'), 'Browser', 'M2 4h20v16H2z', 'M2 8h20M5 6h.01M7.5 6h.01M10 6h.01'],
    ['cloud', loc('Đám mây'), 'Cloud', 'M7 19a5 5 0 0 1-.6-10A6 6 0 0 1 18 9a5 5 0 0 1 0 10z', ''],
    ['storage', loc('Lưu trữ'), 'Storage', 'M4 6l2 14h12l2-14z', 'M4 6c0 1.4 3.6 2.5 8 2.5s8-1.1 8-2.5-3.6-2.5-8-2.5-8 1.1-8 2.5'],
    ['api', loc('API / cổng'), 'API gateway', 'M3 6h18v12H3z', 'M9 10l-2 2 2 2M15 10l2 2-2 2M13 9l-2 6'],
    ['container', 'Container', 'Container', 'M12 2l9 5v10l-9 5-9-5V7z', 'M3 7l9 5 9-5M12 12v10'],
    ['function', loc('Hàm'), 'Function', 'M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z', 'M8 18l4-7M9 6h2l5 12'],
    ['monitor', loc('Máy tính'), 'Monitor', 'M3 4h18v12H3z', 'M8 21h8M12 16v5'],
    ['internet', 'Internet', 'Internet', 'M12 2a10 10 0 1 0 0 20a10 10 0 1 0 0-20z',
      'M2 12h20M12 2c3 3 4 6.5 4 10s-1 7-4 10M12 2c-3 3-4 6.5-4 10s1 7 4 10'],
  ];

  const band = (el) => (api.str(el.text) ? Math.ceil(api.fontPx(el.size, 15) * 1.35) + 6 : 0);
  const iconH = (h, el) => Math.max(h - band(el), 8);
  const ink = (el) => api.onPaper(el.stroke) || api.STROKES.ink;
  const outline = (el) => api.colorOf(el.stroke, 'stroke') || (el.hollow ? api.STROKES.ink : 'rgb(0 0 0 / .14)');
  const fillOf = (el) => (el.hollow ? 'none' : api.colorOf(el.color, 'fill') || api.FILLS.green);
  const strokeAttrs = (stroke) => ({ fill: 'none', stroke, 'stroke-width': 1.5, 'stroke-linecap': 'round', 'stroke-linejoin': 'round' });

  function lines(svg, d, stroke) {
    if (d) api.s('path', { d, ...strokeAttrs(stroke) }, svg);
  }

  let clips = 0;
  function icon(body, detail) {
    return (svg, w, h, el) => {
      const ih = iconH(h, el), k = Math.min(w, ih) / ICON;
      const g = api.s('g', { transform: `translate(${(w - ICON * k) / 2},${(ih - ICON * k) / 2}) scale(${k})` }, svg);
      const inner = el.hollow || !detail ? null : api.colorOf(el.stroke, 'stroke') || api.inkOn(fillOf(el));
      const clip = inner && `wb-stn-${++clips}`;
      if (clip) api.s('path', { d: body }, api.s('clipPath', { id: clip }, g));
      if (clip) api.s('path', { d: body + detail, 'vector-effect': 'non-scaling-stroke', ...strokeAttrs(ink(el)) }, g);
      const shp = api.s('path', { d: body, 'vector-effect': 'non-scaling-stroke' }, g);
      if (clip) api.s('path', { d: body + detail, 'vector-effect': 'non-scaling-stroke', 'clip-path': `url(#${clip})`, ...strokeAttrs(inner) }, g);
      else api.s('path', { d: body + detail, 'vector-effect': 'non-scaling-stroke', ...strokeAttrs(ink(el)) }, g);
      return shp;
    };
  }

  function actor(svg, w, h, el) {
    const ih = iconH(h, el), r = Math.max(Math.min(w / 4, ih / 8), 1), cx = w / 2;
    const neck = 1 + 2 * r, arms = neck + (ih - neck) * 0.2, hip = neck + (ih - neck) * 0.55;
    const shp = api.s('circle', { cx, cy: 1 + r, r }, svg);
    lines(svg, `M${cx},${neck} V${hip} M${w * 0.12},${arms} H${w * 0.88} M${cx},${hip} L${w * 0.18},${ih - 1} M${cx},${hip} L${w * 0.82},${ih - 1}`, ink(el));
    return shp;
  }

  function lollipop(w, ih) {
    const r = Math.max(Math.min(ih / 2 - 1, w / 3), 1);
    return { r, cx: w - 1 - r, cy: ih / 2 };
  }

  const UML = {
    actor: [loc('Tác nhân'), 'Actor', 60, 110, loc('Người dùng'), { draw: actor }],
    usecase: [loc('Ca sử dụng'), 'Use case', 180, 80, loc('Ca sử dụng'), {
      draw: (svg, w, h) => api.s('ellipse', { cx: w / 2, cy: h / 2, rx: Math.max(w / 2 - 1, 0), ry: Math.max(h / 2 - 1, 0) }, svg),
      hit: (x, y, w, h) => ((x - w / 2) / (w / 2)) ** 2 + ((y - h / 2) / (h / 2)) ** 2 <= 1,
      inset: true,
    }],
    component: [loc('Thành phần'), 'Component', 180, 90, loc('Thành phần'), {
      draw(svg, w, h, el) {
        const shp = api.s('rect', { x: 11, y: 1, width: Math.max(w - 12, 0), height: Math.max(h - 2, 0), rx: 2 }, svg);
        for (const y of [h / 3 - 5, (2 * h) / 3 - 5]) {
          const tab = api.s('rect', { x: 1, y, width: 20, height: 10, rx: 1, stroke: outline(el), 'stroke-width': 1.5 }, svg);
          tab.style.fill = fillOf(el);
        }
        return shp;
      },
    }],
    package: [loc('Gói'), 'Package', 180, 110, loc('Gói'), {
      draw(svg, w, h) {
        const tw = Math.min(w * 0.4, 90), th = Math.min(18, h / 4);
        return api.s('path', { d: `M1,${th} V${h - 1} H${w - 1} V${th} Z M1,${th} V1 H${tw} V${th}` }, svg);
      },
    }],
    note: [loc('Ghi chú'), 'Note', 160, 90, loc('Ghi chú'), {
      draw(svg, w, h, el) {
        const f = Math.min(16, w / 4, h / 4);
        const shp = api.s('path', { d: `M1,1 H${w - 1 - f} L${w - 1},${1 + f} V${h - 1} H1 Z` }, svg);
        lines(svg, `M${w - 1 - f},1 V${1 + f} H${w - 1}`, outline(el));
        return shp;
      },
    }],
    interface: [loc('Giao diện (lollipop)'), 'Interface (lollipop)', 90, 60, loc('Giao diện'), {
      draw(svg, w, h, el) {
        const { r, cx, cy } = lollipop(w, iconH(h, el));
        lines(svg, `M1,${cy} H${cx - r}`, ink(el));
        return api.s('circle', { cx, cy, r }, svg);
      },
      hit(x, y, w, h, el = {}) {
        const ih = iconH(h, el), { r, cx, cy } = lollipop(w, ih);
        return y > ih || Math.hypot(x - cx, y - cy) <= r || (x <= cx && Math.abs(y - cy) <= STEM_TOL);
      },
    }],
    node: [loc('Nút (node)'), 'Node', 180, 110, loc('Nút'), {
      draw(svg, w, h, el) {
        const d = Math.min(12, w / 5, h / 5);
        const shp = api.s('path', { d: `M1,${1 + d} L${1 + d},1 H${w - 1} V${h - 1 - d} L${w - 1 - d},${h - 1} H1 Z` }, svg);
        lines(svg, `M1,${1 + d} H${w - 1 - d} V${h - 1} M${w - 1 - d},${1 + d} L${w - 1},1`, outline(el));
        return shp;
      },
    }],
  };

  const UNDER = new Set(['uml.actor', 'uml.interface']);
  const umlItems = Object.entries(UML).map(([k, [label, labelEn, w, h, text, shape]]) => {
    api.addShape('uml.' + k, shape);
    return { name: label, en: labelEn, el: { type: 'shape', kind: 'uml.' + k, w, h, text } };
  });
  const archItems = ARCH.map(([k, label, labelEn, body, detail]) => {
    api.addShape('arch.' + k, { draw: icon(body, detail) });
    UNDER.add('arch.' + k);
    return { name: label, en: labelEn, el: { type: 'shape', kind: 'arch.' + k, w: 80, h: 90, text: label } };
  });

  api.addDecorator((n, el) => {
    if (!api.isObj(el) || el.type !== 'shape' || !UNDER.has(el.kind)) return;
    n.classList.add('wb-stn-under');
    const label = [...n.children].find((c) => c.classList.contains('wb-label'));
    if (!label) return;
    label.style.height = band(el) + 'px';
    label.style.color = 'var(--wb-ink)';
  });

  const catalogue = [['UML', umlItems], [loc('Kiến trúc & mạng'), archItems]];
  if (api.library) catalogue.forEach(([name, items]) => api.library.add(name, items));
  else (api.libraryQueue ||= []).push(...catalogue);
});
