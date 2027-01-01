function initLightbox() {
    if (document.getElementById("lightbox")) {
        return;
    }

    var lightbox = document.createElement("dialog");
    // Leave image links alone when the browser cannot keep focus inside a modal.
    if (!lightbox.showModal) return;
    lightbox.setAttribute("id", "lightbox");
    lightbox.setAttribute("aria-label", "Image preview");

    var closeBtn = document.createElement("button");
    closeBtn.setAttribute("id", "lightbox-close");
    closeBtn.setAttribute("aria-label", "Close lightbox");

    var img = document.createElement("img");
    img.setAttribute("id", "lightbox-img");

    var caption = document.createElement("div");
    caption.setAttribute("id", "lightbox-caption");

    lightbox.appendChild(closeBtn);
    lightbox.appendChild(img);
    lightbox.appendChild(caption);
    document.body.appendChild(lightbox);

    function openLightbox(src, alt) {
        img.setAttribute("src", src);
        img.setAttribute("alt", alt);
        caption.textContent = alt;
        caption.style.display = alt ? "block" : "none";
        if (!lightbox.open) lightbox.showModal();
    }

    function isLightboxImage(element) {
        if (element.tagName !== "IMG") return false;
        if (element.dataset.noLightbox !== undefined) return false;
        var link = element.closest("a[href]");
        if (link && link.hasAttribute("download")) return false;
        if (link && !/\.(?:png|jpe?g|gif|webp|svg|avif|bmp)$/i.test(link.pathname)) return false;
        if (element.height < 50 && element.width < 50) return false;
        
        var contentSelectors = [
            "article",
            ".content",
            ".main-content",
            "main",
            ".td-content",
            ".page-content"
        ];
        
        for (var i = 0; i < contentSelectors.length; i++) {
            if (element.closest(contentSelectors[i])) {
                return true;
            }
        }
        
        return false;
    }

    document.addEventListener("click", function (e) {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) {
            return;
        }
        // Keyboard activation targets the enclosing link rather than its image.
        var target = e.target;
        if (e.detail === 0 && target.tagName === "A" && target.childElementCount === 1 && !target.textContent.trim()) {
            var images = target.querySelectorAll("img");
            if (images.length !== 1) return;
            target = images[0];
        }
        if (!isLightboxImage(target)) return;
        e.preventDefault();
        e.stopPropagation();
        var link = target.closest("a[href]");
        openLightbox(link ? link.href : target.currentSrc || target.getAttribute("src"), target.getAttribute("alt") || "");
    });

    lightbox.addEventListener("click", function (e) {
        if (e.target === lightbox || e.target.id === "lightbox-caption") {
            lightbox.close();
        }
    });

    closeBtn.addEventListener("click", function (e) {
        e.preventDefault();
        e.stopPropagation();
        lightbox.close();
    });
}

initLightbox();

if (window.addEventListener) {
    window.addEventListener("popstate", function() {
        setTimeout(initLightbox, 100);
    });
}


