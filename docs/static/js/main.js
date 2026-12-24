(function ($) {
    'use strict';
    $(function () {
        $('[data-toggle="tooltip"]').tooltip();
        $('[data-toggle="popover"]').popover();
        $('.popover-dismiss').popover({
            trigger: 'focus'
        })
    });

    function bottomPos(element) {
        return element.offset().top + element.outerHeight();
    }
    $(function () {
        var promo = $(".js-td-cover");
        if (!promo.length) {
            return
        }
        var promoOffset = bottomPos(promo);
        var navbarOffset = $('.js-navbar-scroll').offset().top;
        var threshold = Math.ceil($('.js-navbar-scroll').outerHeight());
        if ((promoOffset - navbarOffset) < threshold) {
            $('.js-navbar-scroll').addClass('navbar-bg-onscroll');
        }
        $(window).on('scroll', function () {
            var navtop = $('.js-navbar-scroll').offset().top - $(window).scrollTop();
            var promoOffset = bottomPos($('.js-td-cover'));
            var navbarOffset = $('.js-navbar-scroll').offset().top;
            if ((promoOffset - navbarOffset) < threshold) {
                $('.js-navbar-scroll').addClass('navbar-bg-onscroll');
            } else {
                $('.js-navbar-scroll').removeClass('navbar-bg-onscroll');
                $('.js-navbar-scroll').addClass('navbar-bg-onscroll--fade');
            }
        });
    });
}(jQuery));


/*popup-hidden-div*/

function HideToggleFunction() {
    var hide = document.getElementById("hiddendiv");
    
    if (hide) {
        if (hide.style.display === "block") {
            hide.style.display = "none";
        } else {
            hide.style.display = "block";
        }
    }
}

/*clipboard*/

// Extend clipboard support to standard Hugo/Chroma fenced code blocks and
// to two shapes the .clipboardjs markup misses: <pre class="codeblock-pre">
// blocks without a .clipboardjs child, and bare <pre> blocks that hold raw
// text instead of a <code> child. Hugo renders ``` fences as
// <pre class="chroma"><code> without the .clipboardjs class, so the existing
// clipboard hook misses them too. This block only marks what should be
// copied; the getcodeelement.each() loop below injects the copy button.
// Fixes: https://github.com/meshery/meshery/issues/22425
// Related: https://github.com/meshery/meshery/issues/24537
(function addClipboardToStandardCodeBlocks() {
    $('pre').each(function () {
        var $pre = $(this);
        // Skip blocks that already have or contain .clipboardjs
        if ($pre.hasClass('clipboardjs') || $pre.find('.clipboardjs').length) return;
        var $code = $pre.find('code');
        if ($code.length) {
            $code.addClass('clipboardjs');
            return;
        }
        // <pre class="codeblock-pre"><div class="codeblock">… — the button has
        // to land inside the flex frame, so mark the child the CSS sizes.
        var $codeblock = $pre.children('.codeblock');
        if ($codeblock.length) {
            $codeblock.addClass('clipboardjs');
            return;
        }
        // <pre> with raw text: the block text itself is the copy target. Only
        // text-only blocks are wrapped; an empty block would get a button that
        // copies nothing, and element children are not ours to move.
        if (!$pre.children().length && $pre.text().trim()) {
            $pre.wrapInner('<code class="clipboardjs"></code>');
        }
    });
})();

var getcodeelement = $('.clipboardjs');

getcodeelement.each(function () {
    
    /*trigger*/
    
    var clipButton = '<div class="btn-copy-wrap"><button type="button" class="clipbtn" aria-label="Copy code to clipboard"><i class="far fa-copy" aria-hidden="true"></i></button></div>';
    $(this).after(clipButton);
});

var clipboard = new Clipboard('.clipbtn', {
    text: function (trigger) {
        var container = trigger.closest('pre') || trigger.closest('.highlight') || trigger.closest('.rest-api-try-item__url-wrap');
        var content = container ? container.querySelector('.clipboardjs') : null;
        var text = content ? content.textContent : '';
        // Stop at the last leading newline to preserve the first content line's indentation.
        var block = text.trimEnd().replace(/^\s*\n/, '');
        // Keep the existing trim behavior for all single lines, including padded commands.
        if (!block.includes('\n')) block = block.trimStart();
        return block.replace(/^[ \t]*\$[ \t]+/gm, '');
    }
});

/* Change copy icon to check icon when successfully copied*/
clipboard.on("success", (e) => {
    const button = e.trigger;
    if (button.dataset.isCopying === "true") {
        return;
    }

    const icon = button.querySelector('i');
    if (!icon) return;

    button.dataset.isCopying = "true";
    button.setAttribute('aria-label', 'Copied to clipboard');

    const originalIcon = icon.cloneNode(true);
    const text = document.createElement('span');
    const checkIcon = document.createElement('i');
    checkIcon.className = 'fas fa-check';
    checkIcon.style.color = "var(--brand-color-secondary)";
    checkIcon.setAttribute('aria-hidden', 'true');
    text.appendChild(checkIcon);
    text.appendChild(document.createTextNode(' Copied!'));
    text.style.color = "var(--brand-color-secondary)";

    button.replaceChild(text, icon);

    setTimeout(() => {
        // 1. Always reset accessible name/state first (safe even if detached)
        button.setAttribute('aria-label', 'Copy code to clipboard');
        button.removeAttribute("data-is-copying");
        // 2. Guard only the physical DOM manipulation
        if (button.isConnected === false) {
            return;
        }
        if (text.parentNode === button) {
            button.replaceChild(originalIcon, text);
        }
    }, 2000);
});

const toggleBtnSidebarNav = document.querySelector(".nav-toggle-btn--document");
const docsSidebar = document.querySelector(".left-container");

if (toggleBtnSidebarNav && docsSidebar) {
    // baseof.html has already applied the saved state or viewport default.
    const isOpen = docsSidebar.classList.contains('left-container--active');
    toggleBtnSidebarNav.setAttribute('aria-expanded', String(isOpen));

    toggleBtnSidebarNav.addEventListener("click", () => {
        const isActive = docsSidebar.classList.toggle('left-container--active');
        toggleBtnSidebarNav.setAttribute('aria-expanded', String(isActive));
        localStorage.setItem('leftContainer-state', isActive ? 'active' : 'inactive');
    });
}

const toggleBtnMainNav = document.querySelector(".nav-toggle-btn--main");

if (toggleBtnMainNav) {
    toggleBtnMainNav.addEventListener("click", () => {
        let sidebarNav = document.getElementById("main_navbar")
        if (sidebarNav) {
            sidebarNav.classList.toggle("main-navbar--active")
        }      
    })
}

document.addEventListener("click", (event) => {
    let sidebarNav = document.getElementById("main_navbar")
    if (sidebarNav) {
        let isClickInsideSidebar = sidebarNav.contains(event.target)
        let isClickOnToggleButton = toggleBtnMainNav && toggleBtnMainNav.contains(event.target)

        if (!isClickInsideSidebar && !isClickOnToggleButton) {
            sidebarNav.classList.remove("main-navbar--active")
        }
    }
});

/* Table of Contents Scrollspy & Auto-scroll (Modern Docs) */
function initTableOfContentsScrollSpy() {
    const tocWrapper = document.querySelector(".content-table-wrapper");
    const tocNav = tocWrapper ? (tocWrapper.querySelector(".td-toc nav") || tocWrapper.querySelector("nav")) : null;
    if (!tocWrapper || !tocNav) return;

    const tocLinks = Array.from(tocNav.querySelectorAll('a[href^="#"]'));
    if (!tocLinks.length) return;

    const headings = tocLinks
        .map(link => {
            const href = link.getAttribute("href");
            if (!href || href === "#") return null;
            let id = href.slice(1);
            try {
                id = decodeURIComponent(id);
            } catch (e) {
                // Keep original if decoding fails
            }
            const target = document.getElementById(id);
            return target ? { link, target } : null;
        })
        .filter(Boolean);

    if (!headings.length) return;

    function scrollTocContainer(link) {
        if (!tocWrapper || tocWrapper.offsetParent === null) return;
        const wrapperRect = tocWrapper.getBoundingClientRect();
        const linkRect = link.getBoundingClientRect();
        const padding = 20;

        if (linkRect.top < wrapperRect.top + padding || linkRect.bottom > wrapperRect.bottom - padding) {
            const targetScrollTop = tocWrapper.scrollTop + (linkRect.top - wrapperRect.top) - (wrapperRect.height / 3);
            tocWrapper.scrollTo({
                top: Math.max(0, targetScrollTop),
                behavior: "smooth"
            });
        }
    }

    let activeLink = null;
    function setActive(link) {
        if (!link || link === activeLink) return;
        if (activeLink) activeLink.classList.remove("active");
        link.classList.add("active");
        activeLink = link;
        scrollTocContainer(link);
    }

    function onScroll() {
        const scrollBottom = window.innerHeight + window.scrollY;
        if (scrollBottom >= document.documentElement.scrollHeight - 2) {
            setActive(headings[headings.length - 1].link);
            return;
        }

        const readingOffset = 130;
        let current = headings[0];
        for (let i = 0; i < headings.length; i++) {
            if (headings[i].target.getBoundingClientRect().top <= readingOffset) {
                current = headings[i];
            } else {
                break;
            }
        }
        if (current) setActive(current.link);
    }

    let ticking = false;
    window.addEventListener("scroll", () => {
        if (!ticking) {
            window.requestAnimationFrame(() => {
                onScroll();
                ticking = false;
            });
            ticking = true;
        }
    }, { passive: true });

    headings.forEach(({ link }) => {
        link.addEventListener("click", () => setActive(link));
    });

    onScroll();
}

if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", initTableOfContentsScrollSpy);
} else {
    initTableOfContentsScrollSpy();
}


