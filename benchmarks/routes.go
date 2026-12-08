// Package benchmarks compares Cogwheel's router with Gin, Echo, chi and the standard
// library's ServeMux on the same machine, using the GitHub API route set.
//
//	cd benchmarks && go test -bench=. -benchmem
//
// Fiber is not included: it is built on fasthttp, not net/http, so it cannot be
// driven through http.Handler. It is covered by the end-to-end load tests instead.
package benchmarks

var githubRoutes = []struct{ method, path string }{
	{"GET", "/authorizations"}, {"GET", "/authorizations/{id}"}, {"POST", "/authorizations"}, {"DELETE", "/authorizations/{id}"},
	{"GET", "/applications/{client_id}/tokens/{access_token}"}, {"DELETE", "/applications/{client_id}/tokens"},
	{"GET", "/events"}, {"GET", "/repos/{owner}/{repo}/events"}, {"GET", "/networks/{owner}/{repo}/events"},
	{"GET", "/orgs/{org}/events"}, {"GET", "/users/{user}/received_events"}, {"GET", "/users/{user}/events/orgs/{org}"},
	{"GET", "/notifications"}, {"GET", "/repos/{owner}/{repo}/notifications"}, {"PUT", "/notifications"},
	{"GET", "/notifications/threads/{id}"}, {"GET", "/notifications/threads/{id}/subscription"},
	{"GET", "/repos/{owner}/{repo}/stargazers"}, {"GET", "/users/{user}/starred"}, {"GET", "/user/starred"},
	{"GET", "/user/starred/{owner}/{repo}"}, {"PUT", "/user/starred/{owner}/{repo}"},
	{"GET", "/gists"}, {"GET", "/users/{user}/gists"}, {"GET", "/gists/public"}, {"GET", "/gists/starred"},
	{"GET", "/gists/{id}"}, {"POST", "/gists"}, {"PUT", "/gists/{id}/star"}, {"DELETE", "/gists/{id}"},
	{"GET", "/repos/{owner}/{repo}/git/blobs/{sha}"}, {"POST", "/repos/{owner}/{repo}/git/blobs"},
	{"GET", "/repos/{owner}/{repo}/git/commits/{sha}"}, {"GET", "/repos/{owner}/{repo}/git/refs"},
	{"GET", "/repos/{owner}/{repo}/git/tags/{sha}"}, {"GET", "/repos/{owner}/{repo}/git/trees/{sha}"},
	{"GET", "/issues"}, {"GET", "/user/issues"}, {"GET", "/orgs/{org}/issues"}, {"GET", "/repos/{owner}/{repo}/issues"},
	{"GET", "/repos/{owner}/{repo}/issues/{number}"}, {"POST", "/repos/{owner}/{repo}/issues"},
	{"GET", "/repos/{owner}/{repo}/assignees"}, {"GET", "/repos/{owner}/{repo}/assignees/{assignee}"},
	{"GET", "/repos/{owner}/{repo}/issues/{number}/comments"}, {"POST", "/repos/{owner}/{repo}/issues/{number}/comments"},
	{"GET", "/repos/{owner}/{repo}/labels"}, {"GET", "/repos/{owner}/{repo}/labels/{name}"},
	{"GET", "/repos/{owner}/{repo}/milestones/{number}/labels"}, {"GET", "/emojis"}, {"GET", "/gitignore/templates"},
	{"GET", "/gitignore/templates/{name}"}, {"POST", "/markdown"}, {"GET", "/meta"}, {"GET", "/rate_limit"},
	{"GET", "/users/{user}/orgs"}, {"GET", "/user/orgs"}, {"GET", "/orgs/{org}"}, {"GET", "/orgs/{org}/members"},
	{"GET", "/orgs/{org}/members/{user}"}, {"GET", "/orgs/{org}/teams"}, {"GET", "/teams/{id}"},
	{"GET", "/teams/{id}/members/{user}"}, {"GET", "/repos/{owner}/{repo}/pulls"}, {"GET", "/repos/{owner}/{repo}/pulls/{number}"},
	{"GET", "/repos/{owner}/{repo}/pulls/{number}/commits"}, {"GET", "/repos/{owner}/{repo}/pulls/{number}/files"},
	{"GET", "/repos/{owner}/{repo}/pulls/{number}/merge"}, {"PUT", "/repos/{owner}/{repo}/pulls/{number}/merge"},
	{"GET", "/user/repos"}, {"GET", "/users/{user}/repos"}, {"GET", "/orgs/{org}/repos"}, {"GET", "/repositories"},
	{"POST", "/user/repos"}, {"GET", "/repos/{owner}/{repo}"}, {"GET", "/repos/{owner}/{repo}/contributors"},
	{"GET", "/repos/{owner}/{repo}/languages"}, {"GET", "/repos/{owner}/{repo}/tags"}, {"GET", "/repos/{owner}/{repo}/branches"},
	{"GET", "/repos/{owner}/{repo}/branches/{branch}"}, {"DELETE", "/repos/{owner}/{repo}"},
	{"GET", "/repos/{owner}/{repo}/collaborators/{user}"}, {"GET", "/repos/{owner}/{repo}/commits/{sha}"},
	{"GET", "/repos/{owner}/{repo}/readme"}, {"GET", "/repos/{owner}/{repo}/contents/{path...}"},
	{"GET", "/repos/{owner}/{repo}/releases/{id}/assets"}, {"GET", "/search/repositories"}, {"GET", "/search/code"},
	{"GET", "/users/{user}"}, {"GET", "/user"}, {"GET", "/users"}, {"GET", "/user/emails"},
	{"GET", "/users/{user}/followers"}, {"GET", "/user/followers"}, {"GET", "/users/{user}/following/{target_user}"},
	{"GET", "/user/keys"}, {"GET", "/user/keys/{id}"}, {"DELETE", "/user/keys/{id}"},
}
