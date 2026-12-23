import data from '@/data/docs.json';

/**
 * The documentation pages, generated from the repository's Markdown by scripts/docs.py
 * (CI checks they match). Import this from server components only: it holds every page's text.
 */
export type DocPage = { slug: string; title: string; description: string; source: string; body: string };
export type DocGroup = { title: string; pages: DocPage[] };

/** What the sidebar needs, without the text. */
export type DocNavGroup = { title: string; pages: { slug: string; title: string }[] };

export const docGroups: DocGroup[] = data.groups;
export const docPages: DocPage[] = docGroups.flatMap((g) => g.pages);
export const docNav: DocNavGroup[] = docGroups.map((g) => ({
  title: g.title,
  pages: g.pages.map(({ slug, title }) => ({ slug, title })),
}));

export const findDoc = (slug: string) => docPages.find((p) => p.slug === slug);
