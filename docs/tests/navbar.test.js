const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { test } = require("node:test");
const { runInNewContext } = require("node:vm");

const navbar = readFileSync(require.resolve("../static/js/navbar.js"), "utf8");

function pressSlash({ open = false, hasToggle = true, activeElement = null } = {}) {
  const actions = [];
  const sidebar = {
    classList: { contains: name => name === "left-container--active" && open },
  };
  const elements = {
    "sidebar-search-input": {
      closest: selector => selector === ".left-container" ? sidebar : null,
      focus: () => actions.push("focus"),
    },
    toggleBtnSidebarNav: hasToggle ? { click: () => actions.push("toggle") } : null,
  };
  let keydown;
  const document = {
    activeElement,
    getElementById: id => elements[id],
    addEventListener(type, handler) {
      if (type === "keydown") keydown = handler;
    },
  };
  runInNewContext(navbar, { document });
  keydown({ key: "/", preventDefault: () => actions.push("prevent") });
  return actions;
}

test("/ opens the collapsed sidebar before focusing search", () => {
  assert.deepEqual(pressSlash(), ["toggle", "prevent", "focus"]);
});

test("/ leaves focus and the default action alone when the sidebar cannot open", () => {
  assert.deepEqual(pressSlash({ hasToggle: false }), []);
});

test("/ keeps an open sidebar open", () => {
  assert.deepEqual(pressSlash({ open: true }), ["prevent", "focus"]);
});

test("/ typed in another input leaves the sidebar alone", () => {
  assert.deepEqual(pressSlash({ activeElement: { tagName: "INPUT" } }), []);
});

test("the shortcut uses the docs sidebar toggle and its open state", () => {
  const toggle = readFileSync(require.resolve("../layouts/partials/nav-toggle.html"), "utf8");
  const main = readFileSync(require.resolve("../static/js/main.js"), "utf8");
  const styles = readFileSync(require.resolve("../assets/scss/_sidebar.scss"), "utf8");

  assert.match(toggle, /id=["']toggleBtnSidebarNav["']/);
  assert.match(main, /classList\.toggle\(\s*["']left-container--active["']/);
  assert.match(styles, /\.left-container\s*\{[\s\S]*?&--active\s*\{\s*transform:\s*translateX\(0\)/);
});
