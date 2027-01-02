import React, { useState } from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { describe, expect, it, vi } from 'vitest';

// The tooltip pulls in the pattern-service tree, which this test does not need.
vi.mock('../meshery-mesh-interface/PatternService/CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children }: any) => <>{children}</>,
}));

import PerformanceForm from './PerformanceForm';
import { createPerformanceFormChangeHandler } from './performance-handlers';

type FormProps = React.ComponentProps<typeof PerformanceForm>;

const TestForm = (props: Partial<FormProps>) => (
  <SistentThemeProvider initialMode="light">
    <PerformanceForm
      profileName=""
      meshName=""
      selectedMesh=""
      meshModels={[]}
      url=""
      urlError={false}
      c={0}
      qps={0}
      t="30s"
      tValue="30s"
      tError=""
      headers=""
      cookies=""
      contentType=""
      reqBody=""
      additionalOptions=""
      jsonError={false}
      caCertificate={{}}
      metadata={{ ca_certificate: { name: '' } }}
      loadGenerator="fortio"
      handleChange={() => vi.fn()}
      handleDurationChange={vi.fn()}
      handleInputDurationChange={vi.fn()}
      handleCertificateUpload={vi.fn()}
      {...props}
    />
  </SistentThemeProvider>
);

describe('PerformanceForm upload controls', () => {
  it('gives the options-file and certificate pickers distinct accessible names', () => {
    render(<TestForm />);
    // The pickers live in the collapsed Advanced Options accordion, which hides
    // them from the accessibility tree until it is expanded.
    fireEvent.click(screen.getByRole('button', { name: 'Advanced Options' }));

    const optionsUpload = screen.getByRole('button', {
      name: 'Browse to upload additional options JSON file',
    });
    const certificateUpload = screen.getByRole('button', {
      name: 'Browse to upload SSL CA certificate file',
    });

    expect(optionsUpload).not.toBe(certificateUpload);
    expect(optionsUpload.querySelector('input[type="file"]')).toHaveAttribute('accept', '.json');
    expect(certificateUpload.querySelector('input[type="file"]')).toHaveAttribute('accept', '.crt');
    expect(screen.queryByRole('button', { name: 'Upload Button' })).toBeNull();
  });

  it('does not render an unknown loadGenerator HTML element', () => {
    const { container } = renderForm();

    expect(container.querySelector('loadGenerator')).toBeNull();
  });
});

describe('PerformanceForm Additional Options', () => {
  it('keeps the whole value when options longer than 150 characters are edited', () => {
    const options = JSON.stringify({ labels: 'x'.repeat(300) });
    const setAdditionalOptions = vi.fn();
    const setJsonError = vi.fn();

    const StatefulForm = () => {
      const [additionalOptions, setOptions] = useState(options);
      const handleChange = createPerformanceFormChangeHandler({
        setProfileName: vi.fn(),
        setMeshName: vi.fn(),
        setC: vi.fn(),
        setQps: vi.fn(),
        setHeaders: vi.fn(),
        setCookies: vi.fn(),
        setContentType: vi.fn(),
        setReqBody: vi.fn(),
        setLoadGenerator: vi.fn(),
        setUrl: vi.fn(),
        setCaCertificate: vi.fn(),
        setAdditionalOptions: (value: string) => {
          setAdditionalOptions(value);
          setOptions(value);
        },
        setJsonError,
        setDisableTest: vi.fn(),
        setUrlError: vi.fn(),
        url: 'http://example.com',
        additionalOptions,
      });
      return <TestForm additionalOptions={additionalOptions} handleChange={handleChange} />;
    };
    render(<StatefulForm />);

    const field = screen.getByLabelText<HTMLTextAreaElement>(/^Additional Options/);
    expect(field.value).toBe(options);

    fireEvent.change(field, { target: { value: `${field.value} ` } });

    expect(setAdditionalOptions).toHaveBeenLastCalledWith(`${options} `);
    expect(setJsonError).toHaveBeenLastCalledWith(false);
    expect(field.value).toBe(`${options} `);
  });
});
