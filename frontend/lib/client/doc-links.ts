/** The page served at /docs itself; every other page is /docs/<slug>. */
export const DOCS_HOME = 'overview';

export const docHref = (slug: string) => (slug === DOCS_HOME ? '/docs' : `/docs/${slug}`);
