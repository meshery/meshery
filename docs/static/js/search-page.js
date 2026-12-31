(function ($) {
    'use strict';

    function escapeRegExp(string) {
        return string.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    }

    function escapeHTML(str) {
        return $('<div>').text(str).html();
    }

    function getSiteRootUrl() {
        const rootLink = document.querySelector("a.navbar-brand, #td-section-nav a.tree-root");
        const href = rootLink ? rootLink.getAttribute("href") : "/";
        return new URL(href || "/", window.location.href);
    }

    function resolveSitePath(pathname) {
        if (!pathname || typeof pathname !== "string") return pathname;
        if (/^(?:[a-z]+:)?\/\//i.test(pathname)) return pathname;
        if (/^(?:data:|mailto:|tel:|#)/i.test(pathname)) return pathname;
        if (!pathname.startsWith("/")) return pathname;

        const siteRootPath = getSiteRootUrl().pathname.replace(/\/+$/, "/");
        const siteRootWithoutTrailingSlash = siteRootPath.replace(/\/$/, "");

        if (
            siteRootPath === "/" ||
            pathname === siteRootWithoutTrailingSlash ||
            pathname.startsWith(siteRootPath)
        ) {
            return new URL(pathname, window.location.origin).toString();
        }

        return new URL(pathname.slice(1), getSiteRootUrl()).toString();
    }

    function searchTerms(string) {
        // Lunr splits indexed text on spaces and hyphens, so "cert-manager" is
        // stored as "cert" and "manager". Split the query the same way: an
        // escaped hyphen would search for one term that is never in the index.
        return string
            .split(lunr.tokenizer.separator)
            .filter(term => term && !/^\*+$/.test(term));
    }

    function escapeLunrSearch(terms) {
        return terms
            .map(term => term.replace(/[+&|!(){}\[\]^"~*?:\\]/g, '\\$&'))
            // Match both the exact form and prefix of each term, regardless of order.
            .map(term => `${term} ${term}*`)
            .join(' ');
    }

    function getSafeHighlightedText(text, pattern) {
        if (!pattern) return escapeHTML(text);

        // Capturing the matches keeps the original casing and separators.
        return text.split(pattern).map((part, index) => {
            if (index % 2 === 1) {
                return `<span class="search-highlight">${escapeHTML(part)}</span>`;
            }
            return escapeHTML(part);
        }).join('');
    }

    let searchIndex = null;
    let searchDataMap = null;

    function initSearchIndex(url) {
        return $.ajax({ url: url, dataType: "json" }).then(function (data) {
            searchDataMap = new Map(data.map(item => [item.ref, item]));
            searchIndex = lunr(function () {
                this.ref('ref');
                this.field('title', { boost: 100 });
                this.field('description', { boost: 50 });
                this.field('body');
                data.forEach((doc) => { this.add(doc); });
            });
        });
    }

    function performSearch(query, $status) {
        const terms = searchTerms(query);
        const safeLunrQuery = escapeLunrSearch(terms);
        // A query made only of separators ("--") must not become a bare "*".
        const results = safeLunrQuery
            ? searchIndex.search(safeLunrQuery)
            : [];

        const $list = $('<div class="search-results-list">');

        // Prefer longer prefixes when terms overlap, e.g. "mesh meshery".
        const alternatives = terms
            .map(term => term.replace(/\*+$/, ''))
            .sort((a, b) => b.length - a.length)
            .map(escapeRegExp);
        const highlight = alternatives.length ? new RegExp(`(${alternatives.join('|')})`, 'gi') : undefined;

        results.forEach((r) => {
            const doc = searchDataMap.get(r.ref);

            if (!doc || doc.ref.includes("/project/releases/")) return;
            if (!doc.ref.startsWith("/")) return;

            let snippetRaw = doc.description || (doc.body ? doc.body.substring(0, 300) : "");
            if (snippetRaw.length > 300) snippetRaw = snippetRaw.substring(0, 300) + "...";

            const highlightedTitle = getSafeHighlightedText(doc.title, highlight);

            const $item      = $('<div class="search-result-item">');
            const $titleElem = $('<h2 class="search-result-title">');
            const $bullet    = $('<span class="search-result-bullet" aria-hidden="true">&bull;</span>');
            const $link      = $('<a class="search-result-link">').attr('href', resolveSitePath(doc.ref)).html(highlightedTitle);
            const $snippet   = $('<p class="search-result-snippet">').text(snippetRaw);

            $titleElem.append($bullet).append($link);
            $item.append($titleElem).append($snippet);
            $list.append($item);
        });

        const count = $list.children().length;
        if (count === 0) {
            $status.text('No results found.');
            return;
        }

        $('#search-results').append($list);
        $status.text(`${count} ${count === 1 ? 'result' : 'results'} found.`);
    }

    $(document).ready(function () {
        const urlParams = new URLSearchParams(window.location.search);
        const rawQuery = urlParams.get('q');
        const searchQuery = rawQuery ? rawQuery.trim() : '';
        const $status = $('#search-status');
        const $title = $('#search-title');

        const el = document.querySelector('[data-search-index]');
        const searchIndexUrl = (el && el.getAttribute('data-search-index'))
            ? resolveSitePath(el.getAttribute('data-search-index'))
            : resolveSitePath("/offline-search-index.json");

        if (!searchQuery) {
            $status.text('Please enter a search term.');
            return;
        }

        $title.text(`Showing results for "${searchQuery}"`);

        initSearchIndex(searchIndexUrl).then(function () {
            performSearch(searchQuery, $status);
        }).catch(function (err) {
            console.error("Error loading search index:", err);
            $status.text('Error loading search index. Please check the console.');
        });
    });
})(jQuery);
