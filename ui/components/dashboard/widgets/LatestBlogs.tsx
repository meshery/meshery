import React, { useEffect, useMemo, useState } from 'react';
import { useTheme, PlainCard, BellIcon, DesignIcon } from '@sistent/sistent';
import WidgetErrorFallback from './WidgetErrorFallback';

type DashboardIconProps = {
  fill?: string;
  primaryFill?: string;
  secondaryFill?: string;
  width?: number | string;
  height?: number | string;
};

type LatestBlogsProps = {
  iconsProps?: DashboardIconProps;
};

type Resource = { name: string; link: string; external: true };

const BLOG_FEED_URL = 'https://meshery.io/feed.xml';
const LOADING_RESOURCES: Resource[] = [{ name: 'Loading...', link: '#', external: true }];
const ATOM_NS = 'http://www.w3.org/2005/Atom';
const IANA_ALTERNATE = 'http://www.iana.org/assignments/relation/alternate';

// resolveHref resolves an Atom href against the xml:base chain in scope for the
// element (RFC 4287 section 2 / XML Base), starting from the feed URL. It
// returns null when the result is not a valid URL.
const resolveHref = (el: Element, href: string): string | null => {
  const chain: string[] = [];
  for (let node: Element | null = el; node; node = node.parentElement) {
    const base = node.getAttribute('xml:base');
    if (base) chain.unshift(base);
  }
  try {
    const base = chain.reduce((acc, next) => new URL(next, acc).href, BLOG_FEED_URL);
    return new URL(href, base).href;
  } catch {
    return null;
  }
};

// getEntryLink returns an Atom entry's article URL. Per RFC 4287 section 4.2.7.2
// a <link> with rel="alternate", the registered IANA IRI for it, or no rel
// (which defaults to alternate) is the entry's page. Only the entry's own
// links are considered (not ones nested in its content), and a relative href
// is resolved against xml:base or the feed URL. It falls back to
// <content xml:base> and then '#'.
const getEntryLink = (entry: Element): string => {
  const alternates = Array.from(entry.children).filter((child) => {
    if (child.localName !== 'link' || child.namespaceURI !== ATOM_NS) return false;
    const rel = child.getAttribute('rel');
    return (
      (rel === null || rel === 'alternate' || rel === IANA_ALTERNATE) &&
      !!child.getAttribute('href')
    );
  });
  for (const link of alternates) {
    const resolved = resolveHref(link, link.getAttribute('href') as string);
    if (resolved) return resolved;
  }
  return entry.getElementsByTagName('content')[0]?.getAttribute('xml:base') || '#';
};

const EMPTY_RESOURCES: Resource[] = [{ name: 'No blog posts found.', link: '#', external: true }];

const LatestBlogs = ({ iconsProps }: LatestBlogsProps) => {
  const theme = useTheme();
  const [resources, setResources] = useState<Resource[]>([]);
  const [loading, setLoading] = useState(true);
  const [hasError, setHasError] = useState(false);

  useEffect(() => {
    let isActive = true;

    const fetchBlogFeed = async () => {
      try {
        const response = await fetch(BLOG_FEED_URL);
        if (!response.ok) {
          throw new Error(`Unexpected response status: ${response.status}`);
        }
        const text = await response.text();
        const xmlDoc = new DOMParser().parseFromString(text, 'application/xml');
        const items = Array.from(xmlDoc.getElementsByTagName('entry'));

        const nextResources = items.slice(0, 5).map((item) => {
          const title = item.getElementsByTagName('title')[0]?.textContent || 'No Title';
          const link = getEntryLink(item);

          return {
            name: title,
            link,
            external: true as const,
          };
        });

        if (isActive) {
          setResources(nextResources);
        }
      } catch (error) {
        if (isActive) {
          console.error('Error fetching latest blogs:', error);
          setHasError(true);
        }
      } finally {
        if (isActive) {
          setLoading(false);
        }
      }
    };

    fetchBlogFeed();

    return () => {
      isActive = false;
    };
  }, []);

  const cardResources = useMemo(
    () =>
      resources.map((resource) => ({
        ...resource,
        icon: (
          <DesignIcon
            width="15px"
            height="15px"
            primaryFill="currentColor"
            secondaryFill="currentColor"
          />
        ),
      })),
    [resources],
  );

  if (!loading && hasError) {
    return (
      <WidgetErrorFallback
        widgetTitle="Latest Blogs"
        message="Unable to load the latest blog posts. Please try again later."
      />
    );
  }

  return (
    <PlainCard
      resources={
        loading ? LOADING_RESOURCES : cardResources.length > 0 ? cardResources : EMPTY_RESOURCES
      }
      icon={
        <BellIcon
          {...iconsProps}
          fill={theme.palette.icon.default}
          secondaryFill={theme.palette.background.brand.default}
        />
      }
      title="LATEST BLOGS"
    />
  );
};

export default LatestBlogs;
