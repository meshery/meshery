import React from 'react';
import { render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { alpha, darkModePalette, lightModePalette } from '@sistent/sistent';
import ReactSelectWrapper from './ReactSelectWrapper';
import MultiSelectWrapper, { getMultiSelectOptionHighlight } from './multi-select-wrapper';

let capturedSelectProps: any[] = [];
let themeMode: 'light' | 'dark' = 'light';

const darkCardToken = darkModePalette.background.card;

vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  return {
    ...actual,
    useTheme: () => {
      const isDark = themeMode === 'dark';
      return {
        palette: {
          mode: themeMode,
          background: {
            card: darkCardToken,
            paper: '#fff',
            elevatedComponents: darkModePalette.background.elevatedComponents,
            secondary: lightModePalette.background.secondary,
          },
          common: { white: '#ffffff' },
          primary: { main: '#00B39F' },
          text: {
            default: isDark ? darkModePalette.text.default : lightModePalette.text.default,
            primary: isDark ? darkModePalette.text.default : lightModePalette.text.default,
            disabled: '#999',
          },
          error: { main: '#B32700' },
          border: { strong: '#666' },
          action: { selected: 'rgba(0,0,0,0.08)', hover: 'rgba(0,0,0,0.04)', active: '#999' },
          getContrastText: (bg: string) => actual.createTheme({}).palette.getContrastText(bg),
        },
        typography: { body2: { fontSize: '0.875rem', lineHeight: 1.43 } },
      };
    },
  };
});

vi.mock('react-select/creatable', () => ({
  default: (props) => {
    capturedSelectProps.push(props);
    return <div data-testid="creatable-select" />;
  },
}));

vi.mock('react-select', () => ({
  components: {
    Input: ({ children, selectProps, ...props }) => (
      <div data-has-select-props={String(Boolean(selectProps))}>
        <input data-testid="multi-select-input" {...props} />
        {children}
      </div>
    ),
  },
}));

const lastStyles = () => capturedSelectProps.at(-1).styles;

describe('select wrappers', () => {
  beforeEach(() => {
    capturedSelectProps = [];
    themeMode = 'light';
  });

  it('passes a custom noOptionsMessage to CreatableSelect', () => {
    const customMessage = () => 'Custom empty state';
    render(
      <MultiSelectWrapper
        onChange={vi.fn()}
        options={[]}
        value={[]}
        noOptionsMessage={customMessage}
      />,
    );
    expect(capturedSelectProps.at(-1).noOptionsMessage).toBe(customMessage);
  });

  it('allows selecting options with the same label but different values', () => {
    const onChange = vi.fn();

    const firstEnvironment = { label: 'dev', value: 'env-101' };
    const secondEnvironment = { label: 'dev', value: 'env-202' };

    render(
      <MultiSelectWrapper
        onChange={onChange}
        options={[firstEnvironment, secondEnvironment]}
        value={[firstEnvironment]}
      />,
    );

    capturedSelectProps.at(-1).onChange([firstEnvironment, secondEnvironment], {
      action: 'select-option',
      option: secondEnvironment,
    });

    expect(onChange).toHaveBeenCalledWith([firstEnvironment, secondEnvironment], []);
  });

  it('handles options with undefined values without treating all of them as duplicates', () => {
    const onChange = vi.fn();

    const selectedOption = { label: 'dev', value: undefined };
    const newOption = { label: 'prod', value: undefined };

    render(
      <MultiSelectWrapper
        onChange={onChange}
        options={[selectedOption, newOption]}
        value={[selectedOption]}
      />,
    );

    capturedSelectProps.at(-1).onChange([selectedOption, newOption], {
      action: 'select-option',
      option: newOption,
    });

    expect(onChange).toHaveBeenCalledWith([selectedOption, newOption], []);
  });

  it('removes only the deselected option when selected options have undefined values', () => {
    const onChange = vi.fn();

    const deselectedOption = { label: 'dev', value: undefined };
    const remainingOption = { label: 'prod', value: undefined };

    render(
      <MultiSelectWrapper
        onChange={onChange}
        options={[deselectedOption, remainingOption]}
        value={[deselectedOption, remainingOption]}
      />,
    );

    capturedSelectProps.at(-1).onChange([remainingOption], {
      action: 'deselect-option',
      option: deselectedOption,
    });

    expect(onChange).toHaveBeenCalledWith([remainingOption], [deselectedOption]);
  });

  it('uses the theme card background for the menu in dark mode', () => {
    themeMode = 'dark';
    render(<MultiSelectWrapper onChange={vi.fn()} options={[]} value={[]} />);
    expect(lastStyles().menu({}).backgroundColor).toBe(darkCardToken);
  });

  it('keeps the closed control transparent so it stays attached to the row', () => {
    render(<MultiSelectWrapper onChange={vi.fn()} options={[]} value={[]} />);
    expect(lastStyles().control({}).backgroundColor).toBe('transparent');
  });

  it('hides the placeholder when focused or when input has a value', () => {
    render(<MultiSelectWrapper onChange={vi.fn()} options={[]} value={[]} />);
    const { placeholder } = lastStyles();
    const base = { display: 'block' };
    expect(placeholder(base, { isFocused: true, selectProps: { inputValue: '' } }).display).toBe(
      'none',
    );
    expect(
      placeholder(base, { isFocused: false, selectProps: { inputValue: 'abc' } }).display,
    ).toBe('none');
    expect(placeholder(base, { isFocused: false, selectProps: { inputValue: '' } }).display).toBe(
      'block',
    );
  });

  it('uses a primary-tinted option highlight (not action.hover)', () => {
    expect(
      getMultiSelectOptionHighlight({ palette: { mode: 'dark', primary: { main: '#00B39F' } } }),
    ).toBe(alpha('#00B39F', 0.28));
    expect(
      getMultiSelectOptionHighlight({ palette: { mode: 'light', primary: { main: '#00B39F' } } }),
    ).toBe(alpha('#00B39F', 0.12));
  });

  it('paints chip label and remove with the same opaque fill and contrast text', () => {
    const check = (mode: 'light' | 'dark') => {
      themeMode = mode;
      capturedSelectProps = [];
      render(<MultiSelectWrapper onChange={vi.fn()} options={[]} value={[]} />);
      const label = lastStyles().multiValueLabel({});
      const remove = lastStyles().multiValueRemove({});
      const expectedBg =
        mode === 'dark'
          ? darkModePalette.background.elevatedComponents
          : lightModePalette.background.secondary;
      expect(label.backgroundColor).toBe(expectedBg);
      expect(remove.backgroundColor).toBe(expectedBg);
      expect(label.color).toBe(remove.color);
      expect(label.color).not.toBe(expectedBg);
    };
    check('dark');
    check('light');
  });

  it('allows selecting both options with the same label when neither is selected', () => {
    const onChange = vi.fn();

    const firstEnvironment = { label: 'dev', value: 'env-101' };
    const secondEnvironment = { label: 'dev', value: 'env-202' };

    render(
      <MultiSelectWrapper
        onChange={onChange}
        options={[firstEnvironment, secondEnvironment]}
        value={[]}
      />,
    );

    capturedSelectProps.at(-1).onChange([firstEnvironment, secondEnvironment], {
      action: 'select-option',
      option: secondEnvironment,
    });

    expect(onChange).toHaveBeenCalledWith([firstEnvironment, secondEnvironment], []);
  });

  it('marks Mui-selected from isSelected only, not isFocused alone', () => {
    render(
      <MultiSelectWrapper
        onChange={vi.fn()}
        options={[
          { label: 'All', value: '*' },
          { label: 'Production', value: 'prod' },
        ]}
        value={[]}
      />,
    );
    const Option = capturedSelectProps.at(-1).components.Option;
    const option = (isFocused: boolean, isSelected: boolean) => (
      <Option
        innerRef={vi.fn()}
        innerProps={{ onClick: vi.fn(), role: 'option' }}
        isFocused={isFocused}
        isSelected={isSelected}
        label="Production"
        value="prod"
      />
    );

    const { container, rerender } = render(option(true, true));
    expect(container.querySelector('[data-testid="multi-select-option"]')).toHaveClass(
      'Mui-selected',
    );
    rerender(option(false, true));
    expect(container.querySelector('[data-testid="multi-select-option"]')).toHaveClass(
      'Mui-selected',
    );
    rerender(option(true, false));
    expect(container.querySelector('[data-testid="multi-select-option"]')).not.toHaveClass(
      'Mui-selected',
    );
  });

  it('renders ReactSelectWrapper option content without a menu context error', () => {
    render(
      <ReactSelectWrapper
        label="Environment"
        placeholder="Select environment"
        onChange={vi.fn()}
        options={[{ label: 'Production', value: 'prod' }]}
        value={null}
      />,
    );
    const Option = capturedSelectProps.at(-1).components.Option;
    render(
      <Option
        innerRef={vi.fn()}
        innerProps={{ onClick: vi.fn(), role: 'option' }}
        isFocused={false}
        isSelected={false}
      >
        Production
      </Option>,
    );
    expect(screen.getByText('Production')).toBeInTheDocument();
  });

  it('merges external aria-describedby onto CustomInput and omits it when absent', () => {
    render(
      <MultiSelectWrapper
        onChange={vi.fn()}
        options={[]}
        value={[]}
        aria-describedby="connection-environments-hint-conn-1"
      />,
    );
    const selectPropsWithHint = capturedSelectProps.at(-1);
    const InputWithHint = selectPropsWithHint.components.Input;

    const { rerender } = render(
      <InputWithHint
        selectProps={selectPropsWithHint}
        aria-describedby="react-select-2-placeholder"
      />,
    );
    expect(screen.getByTestId('multi-select-input')).toHaveAttribute(
      'aria-describedby',
      'react-select-2-placeholder connection-environments-hint-conn-1',
    );

    rerender(<InputWithHint selectProps={selectPropsWithHint} />);
    expect(screen.getByTestId('multi-select-input')).toHaveAttribute(
      'aria-describedby',
      'connection-environments-hint-conn-1',
    );

    rerender(
      <InputWithHint
        selectProps={selectPropsWithHint}
        aria-describedby="connection-environments-hint-conn-1"
      />,
    );
    expect(screen.getByTestId('multi-select-input')).toHaveAttribute(
      'aria-describedby',
      'connection-environments-hint-conn-1',
    );

    capturedSelectProps = [];
    render(<MultiSelectWrapper onChange={vi.fn()} options={[]} value={[]} />);
    const selectPropsWithoutHint = capturedSelectProps.at(-1);
    const InputWithoutHint = selectPropsWithoutHint.components.Input;

    rerender(
      <InputWithoutHint
        selectProps={selectPropsWithoutHint}
        aria-describedby="react-select-2-placeholder"
      />,
    );
    expect(screen.getByTestId('multi-select-input')).toHaveAttribute(
      'aria-describedby',
      'react-select-2-placeholder',
    );

    rerender(<InputWithoutHint selectProps={selectPropsWithoutHint} />);
    expect(screen.getByTestId('multi-select-input')).not.toHaveAttribute('aria-describedby');
  });
});
