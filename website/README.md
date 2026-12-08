# cogwheel website

The marketing site and documentation, built with [Astro](https://astro.build)
and [Starlight](https://starlight.astro.build). The docs themselves live in
[`../docs`](../docs): `scripts/sync-docs.mjs` copies them in at build time
(titles become frontmatter, links between docs become site URLs), and the
sidebar follows [`../docs/README.md`](../docs/README.md). Edit the docs there,
not under `src/content`.

```bash
npm ci
npm run dev       # http://localhost:4321, rebuilds on save
npm run build     # dist/, then checks every internal link and #anchor
npm run preview   # serve dist/
```

- `src/pages/index.astro` and `src/styles/home.css`: the homepage
- `src/styles/docs.css`: the docs theme
- `scripts/make-og.mjs`: renders `public/og.png`, the link preview image

It deploys to Vercel from `main` (root directory `website`, settings in
`vercel.json`). The build fails if a link or anchor is broken.
