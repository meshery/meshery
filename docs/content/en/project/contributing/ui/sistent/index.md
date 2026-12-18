---
title: Contributing to Meshery UI - Sistent
description: How to contribute to the Meshery's web-based UI using sistent design system.
categories: [contributing]
aliases: [/project/contributing/contributing-ui-sistent]
---

<div class="prereqs"><p><strong style="font-size: 20px;">Prerequisite Reading</strong></p>
  <ol><li><a href="{{< ref "project/contributing/ui/ui" >}}">Contributing to Meshery UI</a></li></ol>
</div>

## <a name="contributing-ui-sistent">Contributing to Meshery UI - Sistent</a>

`Sistent` is the design system used by Meshery UI. Sistent is an open source design system that offers building blocks to create consistent, accessible, and user-friendly interfaces. It's aimed at developers who want to design applications aligned with the same brand and ensure a uniform user experience across different products.

Sistent leverages Material UI libraries and provides a custom theme on top of it for a consistent look and feel. It includes components, icons, and design tokens that developers can readily integrate into their applications. By using Sistent, developers can save time and effort while maintaining a high-quality user experience throughout Meshery.

**Example**

- This `Modal` is a Sistent Standard Modal used in validation of design.

<a href="images/sistent-modal.png">
<img style="width: 600px;" src="images/sistent-modal.png" alt="Sistent Modal" />
</a>

### How to use Sistent in Meshery UI

**Table of Contents**

- [Usage](#usage)
- [How to use Sistent tokens/theme colors](#how-to-use-tokenscolors-from-sistent-theme)
- [Design-system and theme guardrails](#design-system-and-theme-guardrails)

The Sistent design system includes a variety of base components such as `Button`, `Textfield`, `Checkbox`, and more. These components are designed to be flexible and customizable, allowing developers to easily adapt them to their specific needs while maintaining a consistent design language across the application.

### Usage

- **Import any base or custom component from `@sistent/sistent`**. Here's how you can do it:

```javascript
import { Button } from "@sistent/sistent";

function MyComponent({ onClick }) {
  return (
    <div>
      <Button
        variant="contained"
        onClick={onClick}
      >
        {/* Text to display */}
        Click Me
      </Button>
    </div>
  );
}

export default MyComponent;
```

### How to use `Tokens/Colors` from Sistent theme

Let's start with a few of the common terms that we will come across frequently, as understanding what they mean will inform us of applicable use cases and proper procedures that should not be overlooked.

- **Theme:**
A theme provides a cohesive and consistent look and feel for a product, achieved through harmonious color palettes, legible fonts, and layout patterns. Sistent specifies both light and dark themes.

- **Value:**
A value is a unique visual attribute assigned to a token via themes, such as hex codes or RGBA values, used to highlight specific colors. Avoid referencing exact values directly to ensure consistency; instead, use tokens to manage and implement reusable values.

- **Tokens:**
Tokens serve as a shared language between design and development, detailing how to build user interfaces. Tokens represent context (background, text, component), role (success, warning, brand, inverse), and modifiers (secondary, tertiary, hover) derived from the color palette.

- **Role:**
Roles specify the context for applying colors. Different roles can share the same value but will have different use cases due to the token structure. These values can vary depending on the current theme.

#### How to use these tokens/colors from Sistent theme

- Import the `useTheme` hook from `@sistent/sistent` to access the current theme.
- Utilize the `useTheme` hook to access theme properties and apply them to your components, such as setting the background style of the `Button`.

```javascript
import { Button, useTheme } from "@sistent/sistent";

function MyComponent({ onClick }) {
  const theme = useTheme();
  return (
    <div>
      <Button
        variant="contained"
        onClick={onClick}
        style={{
          background: theme.palette.background.default,
          color: theme.palette.text.secondary,
        }}
      >
        {/* Text to display */}
        Click Me
      </Button>
    </div>
  );
}

export default MyComponent;
```

{{% alert color="info" title="NOTE" %}}
The tokens and their roles are specific to their use. For example, use the background palette for background styles and the text palette for text styles.
{{% /alert %}}

### Design-system and theme guardrails

Meshery UI uses automated audit scripts and companion ESLint rules in `ui/eslint.config.js` to keep components aligned with `@sistent/sistent` and theme tokens:

- **Direct MUI import audit (`npm run audit:mui`):** Runs `ui/scripts/audit-mui.js`, scanning `ui/` and `install/docker-extension/ui/` for imports from `@mui/*`, `@material-ui/*`, and `@rjsf/mui` outside explicit allowlists. In `ui/`, the allowlisted wrapper files are `theme/index.ts`, `components/shared/TreeView/TreeView.tsx`, `components/shared/DatePicker/index.ts`, `components/shared/DatePicker/MesheryDateTimePicker.tsx`, `components/shared/FormFields/RJSFProvider.tsx`, and `remote-component.config.js`. Companion ESLint rule: `no-restricted-imports` (`warn`).
- **Color-literal audit (`npm run audit:hex`):** Runs `ui/scripts/audit-hex.js`, scanning `.ts`, `.tsx`, `.js`, and `.jsx` files under `ui/` (excluding `theme/`, `assets/`, `lib/`, `public/`, `tests/`, `scripts/`, `eslint.config.js`, and test files) for hardcoded hex colors (`#RGB`, `#RGBA`, `#RRGGBB`, `#RRGGBBAA`) and `rgb()`/`rgba()` literals. It is broader than ESLint's `no-restricted-syntax` (`warn`) rule because it also catches color literals embedded inside longer strings (such as `'1px solid #F91313'`).

Run both checks from `ui/`:

{{< code code=`cd ui
npm run audit:mui
npm run audit:hex` >}}

Both scripts exit with code `0` by default (pass `--all` to list every matching file or `--json` for JSON output). To exit with code `1` locally when any non-allowlisted `@mui/*`, `@material-ui/*`, or `@rjsf/mui` import is present, run:

{{< code code=`node scripts/audit-mui.js --fail-on-new` >}}

#### Fixing common violations

- Replace `@mui/material` and `@mui/icons-material` imports with components and icons from `@sistent/sistent` (or an SVG component under `ui/assets/icons/`).
- Use the shared wrappers under `ui/components/shared/` for date pickers, tree views, and RJSF forms instead of importing `@mui/x-*` or `@rjsf/mui` directly.
- Replace hardcoded hex and `rgb()`/`rgba()` values with `theme.palette.*` tokens via `useTheme()`, `styled()`, `alpha()`, `lighten()`, or `darken()` imported from `@/theme` (which re-exports Sistent's theme helpers and bridges `darken`).
