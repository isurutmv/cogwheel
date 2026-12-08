// @ts-check
import { readFileSync } from 'node:fs';
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import { GITHUB, siteURL } from './scripts/links.mjs';

// The production URL on Vercel, or localhost in development.
const site = process.env.VERCEL_PROJECT_PRODUCTION_URL
	? `https://${process.env.VERCEL_PROJECT_PRODUCTION_URL}`
	: 'http://localhost:4321';

/**
 * The sidebar mirrors docs/README.md: each "**Group**" line starts a group and
 * each list item's links become its entries, so the docs index and the site
 * navigation can't drift apart.
 */
function sidebar() {
	const index = readFileSync(new URL('../docs/README.md', import.meta.url), 'utf8');
	/** @type {{ label: string, items: { label: string, link: string }[] }[]} */
	const groups = [];
	for (const line of index.split('\n')) {
		const group = line.match(/^\*\*(.+)\*\*\s*$/);
		if (group) {
			groups.push({ label: group[1], items: [] });
			continue;
		}
		if (!line.startsWith('- ') || groups.length === 0) continue;
		for (const [, label, target] of line.matchAll(/\[([^\]]+)\]\(([^)]+)\)/g)) {
			const repoPath = target.startsWith('../') ? target.slice(3) : `docs/${target}`;
			groups[groups.length - 1].items.push({
				label: label[0].toUpperCase() + label.slice(1),
				link: siteURL(repoPath),
			});
		}
	}
	groups[0].items.unshift({ label: 'Overview', link: '/docs/' });
	return groups;
}

export default defineConfig({
	site,
	trailingSlash: 'always',
	integrations: [
		starlight({
			title: 'Cogwheel',
			description:
				"Laravel's productivity, Go's speed: a batteries-included web framework for Go.",
			logo: { src: './src/assets/logo.svg' },
			favicon: '/favicon.svg',
			social: [{ icon: 'github', label: 'GitHub', href: GITHUB }],
			customCss: ['./src/styles/docs.css'],
			sidebar: sidebar(),
			lastUpdated: false,
			head: [
				{ tag: 'meta', attrs: { property: 'og:image', content: `${site}/og.png` } },
				{ tag: 'meta', attrs: { name: 'twitter:card', content: 'summary_large_image' } },
			],
		}),
	],
});
