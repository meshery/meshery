import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { describe, expect, it, vi } from 'vitest';

// The tooltip pulls in the pattern-service tree, which this test does not need.
vi.mock('../meshery-mesh-interface/PatternService/CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children }: any) => <>{children}</>,
}));

import PerformanceForm from './PerformanceForm';

const renderForm = () =>
  render(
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
      />
    </SistentThemeProvider>,
  );

describe('PerformanceForm upload controls', () => {
  it('gives the options-file and certificate pickers distinct accessible names', () => {
    renderForm();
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
