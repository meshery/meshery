const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { test } = require("node:test");
const { runInNewContext } = require("node:vm");

const navbar = readFileSync(require.resolve("../static/js/navbar.js"), "utf8");

function pressSlash({ open = false, activeElement = null } = {}) {
  const actions = [];
  const sidebar = {
    classList: { contains: name => name === "left-container--active" && open },
  };
  const elements = {
    "sidebar-search-input": {
      closest: selector => selector === ".left-container" ? sidebar : null,
      focus: () => actions.push("focus"),
    },
    toggleBtnSidebarNav: { click: () => actions.push("toggle") },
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
  assert.deepEqual(pressSlash(), ["prevent", "toggle", "focus"]);
});

test("/ keeps an open sidebar open", () => {
  assert.deepEqual(pressSlash({ open: true }), ["prevent", "focus"]);
});

test("/ typed in another input leaves the sidebar alone", () => {
  assert.deepEqual(pressSlash({ activeElement: { tagName: "INPUT" } }), []);
});
