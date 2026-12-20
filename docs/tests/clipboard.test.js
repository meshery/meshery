const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const test = require('node:test');
const vm = require('node:vm');

// Capture the text callback that main.js hands to ClipboardJS.
function copyCode(textContent) {
    const source = readFileSync(join(__dirname, '../static/js/main.js'), 'utf8');
    const jQuery = () => ({ each() {} });
    const context = {
        $: jQuery, jQuery,
        document: { querySelector: () => null, addEventListener() {} },
        Clipboard: class {
            constructor(_selector, options) {
                this.text = options.text;
            }
            on() {}
        },
    };
    vm.runInNewContext(source, context);
    const pre = { querySelector: () => ({ textContent }) };
    return context.clipboard.text({ closest: () => pre });
}

test('strips shell prompts without removing blank lines between commands', () => {
    const block = '$ mesheryctl version\n\n  $\tmesheryctl system status\n';
    assert.equal(copyCode(block), 'mesheryctl version\n\nmesheryctl system status');
});

test('keeps a literal dollar sign on its own line inside a here-document', () => {
    const block = "$ cat <<'EOF'\n$\nEOF\n";
    assert.equal(copyCode(block), "cat <<'EOF'\n$\nEOF");
});

test('leaves shell variables and dollar signs in command arguments alone', () => {
    assert.equal(copyCode('$ echo "$HOME" "$ 5"'), 'echo "$HOME" "$ 5"');
});
