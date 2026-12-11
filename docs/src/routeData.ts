import {
	defineRouteMiddleware,
	type StarlightRouteData,
} from "@astrojs/starlight/route-data";

type Entry = StarlightRouteData["sidebar"][number];
type Link = Extract<Entry, { type: "link" }>;

const links = (entries: Entry[]): Link[] =>
	entries.flatMap((entry) =>
		entry.type === "link" ? [entry] : links(entry.entries),
	);

// Developers using Kourou and operators running it each read only their own tree:
// a page shows only the top sidebar group holding it, and its previous and next links stay in it.
export const onRequest = defineRouteMiddleware((context) => {
	const route = context.locals.starlightRoute;
	const tree = route.sidebar.find(
		(entry) =>
			entry.type === "group" &&
			links(entry.entries).some((link) => link.isCurrent),
	);
	if (tree?.type !== "group") return;
	route.sidebar = tree.entries;

	const inTree = new Set(links(tree.entries).map((link) => link.href));
	const { prev, next } = route.pagination;
	if (prev && !inTree.has(prev.href)) route.pagination.prev = undefined;
	if (next && !inTree.has(next.href)) route.pagination.next = undefined;
});
