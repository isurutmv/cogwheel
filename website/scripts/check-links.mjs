// Fails the build when a page links to a missing page, file or #anchor on
// this site. External links aren't fetched.

import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';

const dist = join(dirname(fileURLToPath(import.meta.url)), '..', 'dist');

function htmlFiles(dir) {
	return readdirSync(dir).flatMap((name) => {
		const p = join(dir, name);
		if (statSync(p).isDirectory()) return name === 'pagefind' ? [] : htmlFiles(p);
		return name.endsWith('.html') ? [p] : [];
	});
}

const ids = new Map();
function idsOf(file) {
	if (!ids.has(file)) {
		const html = readFileSync(file, 'utf8');
		ids.set(file, new Set([...html.matchAll(/\sid="([^"]+)"/g)].map((m) => m[1])));
	}
	return ids.get(file);
}

/** The built file a site path serves, if any. */
function target(path) {
	const clean = decodeURIComponent(path);
	for (const candidate of [join(dist, clean), join(dist, clean, 'index.html')]) {
		if (existsSync(candidate) && statSync(candidate).isFile()) return candidate;
	}
	return null;
}

const problems = [];
let checked = 0;
for (const file of htmlFiles(dist)) {
	const page = '/' + relative(dist, dirname(file)).replace(/\\/g, '/') + '/';
	const html = readFileSync(file, 'utf8');
	for (const [, attr, url] of html.matchAll(/\s(href|src)="([^"]*)"/g)) {
		if (/^([a-z]+:|\/\/)/i.test(url) || url === '') continue;
		const [pathAndQuery, hash] = url.replace(/&amp;/g, '&').split('#');
		const path = pathAndQuery.split('?')[0];
		const resolved = path === '' ? file : target(path.startsWith('/') ? path : new URL(path, 'http://x' + page).pathname);
		checked++;
		if (!resolved) {
			problems.push(`${page}: ${attr}="${url}" points nowhere`);
			continue;
		}
		if (hash && resolved.endsWith('.html') && !idsOf(resolved).has(decodeURIComponent(hash))) {
			problems.push(`${page}: ${attr}="${url}" has no #${hash} on the page`);
		}
	}
}

if (problems.length) {
	console.error(`check-links: ${problems.length} broken of ${checked} links\n  ` + problems.join('\n  '));
	process.exit(1);
}
console.log(`check-links: ${checked} links ok`);
