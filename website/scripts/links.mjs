// Where repository paths live on the website (or on GitHub).

export const GITHUB = 'https://github.com/isurutmv/cogwheel';

// Repository files published as doc pages, keyed by their repository path.
export const extraPages = {
	'CHANGELOG.md': 'changelog',
	'SECURITY.md': 'security-policy',
};

/** The site URL for a repository path, or a GitHub URL when it isn't a page. */
export function siteURL(repoPath, hash = '') {
	if (repoPath === 'docs/README.md' || repoPath === 'docs') return '/docs/' + hash;
	const doc = repoPath.match(/^docs\/([a-z0-9-]+)\.md$/);
	if (doc) return `/docs/${doc[1]}/` + hash;
	if (extraPages[repoPath]) return `/docs/${extraPages[repoPath]}/` + hash;
	if (repoPath === 'README.md' || repoPath === '') return GITHUB + '#readme';
	const kind = /\.[a-z0-9]+$/i.test(repoPath) ? 'blob' : 'tree';
	return `${GITHUB}/${kind}/main/${repoPath}` + hash;
}
