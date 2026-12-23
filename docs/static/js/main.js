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
const sidebarNav = document.getElementById("main_navbar");
const menuIcon = document.getElementById("menu-nav-toggle-btn");

if (toggleBtnMainNav && sidebarNav) {
    const setMainNavState = (isOpen) => {
        sidebarNav.classList.toggle("main-navbar--active", isOpen);

        toggleBtnMainNav.setAttribute("aria-expanded", String(isOpen));
        toggleBtnMainNav.setAttribute(
            "aria-label",
            isOpen ? "Close navigation menu" : "Open navigation menu"
        );

        if (menuIcon) {
            menuIcon.classList.toggle("is-open", isOpen);
        }
    };

    toggleBtnMainNav.addEventListener("click", () => {
        const isOpen = sidebarNav.classList.contains("main-navbar--active");
        setMainNavState(!isOpen);
    });

    document.addEventListener("click", (event) => {
        const isClickInsideSidebar = sidebarNav.contains(event.target);
        const isClickOnToggleButton = toggleBtnMainNav.contains(event.target);

        if (!isClickInsideSidebar && !isClickOnToggleButton) {
            if (sidebarNav.contains(document.activeElement)) {
                toggleBtnMainNav.focus();
            }
            setMainNavState(false);
        }
    });

    // Close the mobile navigation when Escape is pressed.
    document.addEventListener("keydown", (event) => {
        if (
            event.key === "Escape" &&
            sidebarNav.classList.contains("main-navbar--active")
        ) {
            setMainNavState(false);
            toggleBtnMainNav.focus();
        }
    });
}

