// Copies the repository's Markdown docs into Starlight's content folder, so
// docs/*.md stays the single source (readable on GitHub as well):
//
//   - the first "# Title" line becomes frontmatter (title, description)
//   - links between docs become site URLs (tutorial.md -> /docs/tutorial/)
//   - links to other repository files point at GitHub
//   - "Edit page" links open the original file on GitHub
//
// The output folder is generated; don't edit it by hand.

import { mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join, posix } from 'node:path';
import { fileURLToPath } from 'node:url';
import { GITHUB, extraPages, siteURL } from './links.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const repo = join(here, '..', '..');
const out = join(here, '..', 'src', 'content', 'docs', 'docs');

// Code block languages the highlighter doesn't know, and what to show them as.
const langAliases = { cron: 'txt' };

/**
 * Rewrites relative Markdown links in text from the file at repoPath, and
 * renames code block languages the highlighter doesn't know.
 */
function rewriteLinks(text, repoPath) {
	const dir = posix.dirname(repoPath);
	let fence = null;
	return text
		.split('\n')
		.map((line) => {
			const f = line.match(/^(\s*)(```+|~~~+)(\S*)(.*)$/);
			if (f) {
				if (!fence) {
					fence = f[2][0];
					const lang = langAliases[f[3]];
					if (lang) return f[1] + f[2] + lang + f[4];
				} else if (f[2][0] === fence) fence = null;
				return line;
			}
			if (fence) return line;
			// Leave inline code alone: split on backtick spans and rewrite the rest.
			return line
				.split(/(`[^`]*`)/)
				.map((part) =>
					part.startsWith('`')
						? part
						: part.replace(/\]\(([^)\s]+)\)/g, (m, target) => {
								if (/^([a-z]+:|#|\/)/i.test(target)) return m;
								const [path, hash = ''] = target.split(/(?=#)/);
								const resolved = posix.normalize(posix.join(dir, path)).replace(/\/$/, '');
								return `](${siteURL(resolved === '.' ? '' : resolved, hash)})`;
							}),
				)
				.join('');
		})
		.join('\n');
}

/** Plain text of the first paragraph, for the page description. */
function firstParagraph(body) {
	for (const block of body.split(/\n\s*\n/)) {
		const b = block.trim();
		if (!b || /^(#|```|~~~|[-*|>]|\d+\.|<)/.test(b)) continue;
		const text = b
			.replace(/\s+/g, ' ')
			.replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
			.replace(/[*_`]/g, '')
			.trim();
		return text.length > 200 ? text.slice(0, 197).replace(/\s+\S*$/, '') + '…' : text;
	}
	return '';
}

function convert(repoPath, slug, titleOverride) {
	const src = readFileSync(join(repo, repoPath), 'utf8').replace(/\r\n/g, '\n');
	const m = src.match(/^# (.+)\n/);
	if (!m) throw new Error(`${repoPath}: the first line must be a "# Title" heading`);
	const title = titleOverride ?? m[1].trim();
	const body = rewriteLinks(src.slice(m[0].length).replace(/^\n+/, ''), repoPath);
	const description = firstParagraph(body);
	const front = [
		'---',
		`title: ${JSON.stringify(title)}`,
		description && `description: ${JSON.stringify(description)}`,
		`editUrl: ${JSON.stringify(`${GITHUB}/edit/main/${repoPath}`)}`,
		'---',
	]
		.filter((l) => l !== '')
		.join('\n');
	writeFileSync(join(out, `${slug}.md`), front + '\n\n' + body);
}

rmSync(out, { recursive: true, force: true });
mkdirSync(out, { recursive: true });

let count = 0;
for (const file of readdirSync(join(repo, 'docs')).sort()) {
	if (!file.endsWith('.md')) continue;
	if (file === 'README.md') convert('docs/README.md', 'index', 'Documentation');
	else convert(`docs/${file}`, file.replace(/\.md$/, ''));
	count++;
}
for (const [path, slug] of Object.entries(extraPages)) {
	convert(path, slug);
	count++;
}
console.log(`sync-docs: ${count} pages`);
