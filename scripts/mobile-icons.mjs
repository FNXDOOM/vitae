// Original Vitae navigation artwork, 2026-12-25. The PNGs are checked in;
// rerun with `node scripts/mobile-icons.mjs` when editing these paths.
import sharp from "sharp";

const icons = {
  home: "M2.5 11 12 3l9.5 8M5 10v10h5v-6h4v6h5V10",
  track: "M8 7V4h8v3M3 7h18v13H3zM3 11l9 3 9-3M12 12v4",
  find: "M17.5 10.5a7 7 0 1 1-14 0 7 7 0 0 1 14 0ZM16 16l5 5",
  docs: "M5 2.5h9l5 5v14H5zM14 3v5h5M8.5 12h7M8.5 16h5",
  calendar: "M3 5.5h18V21H3zM7.5 3v5m9-5v5M3 10h18M7 14h2m3 0h1m3 0h1M7 17.5h2m3 0h1",
  inbox: "M2.5 14 6 5h12l3.5 9v6h-19zM3 14h5l2 2h4l2-2h5",
  bookmark: "M6 3h12v18l-6-4-6 4z",
  folder: "M3 5h6l2 2h10v12.5H3zM3 10.5h18",
  papers: "M7 3h13v14H7zM4 7v14h12M10 7h7M10 10.5h5M10 14h3",
};

for (const [name, d] of Object.entries(icons)) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="96" height="96" viewBox="0 0 24 24">
    <path d="${d}" fill="none" stroke="black" stroke-width="1.85" stroke-linejoin="round" stroke-linecap="round"/>
  </svg>`;
  await sharp(Buffer.from(svg)).png().toFile(`mobile/assets/icons/${name}.png`);
}
