import { test as base, expect } from '@playwright/test';
import fs from 'fs';
import os from 'os';
import * as yaml from 'js-yaml';

/* eslint-disable react-hooks/rules-of-hooks */

interface KubeConfig {
  'current-context'?: string;
  contexts?: Array<{
    name: string;
    context?: {
      cluster?: string;
    };
  }>;
  clusters?: Array<{
    name: string;
    cluster?: {
      kind?: string;
    };
  }>;
}

export interface ProjectFixtures {
  provider: string;
  clusterMetaData: {
    name: string;
    kind: string;
  };
}

export const test = base.extend<ProjectFixtures>({
  // Define an option and provide a default value.
  // We can later override it in the config.
  provider: ['Local', { option: true }],

  clusterMetaData: async ({}, use) => {
    const kubeConfigPath = `${os.homedir()}/.kube/config`;
    const kubeConfigRaw = fs.readFileSync(kubeConfigPath, 'utf8');
    const kubeConfig = yaml.load(kubeConfigRaw) as KubeConfig;

    const currentContextName = kubeConfig['current-context'];
    const context = kubeConfig.contexts?.find((ctx) => ctx.name === currentContextName);
    const clusterName = context?.context?.cluster;
    const clusterEntry = kubeConfig.clusters?.find((c) => c.name === clusterName);

    const clusterMetaData = {
      name: clusterName || 'kind-kind-cluster',
      kind: clusterEntry?.cluster?.kind || 'Kubernetes',
    };

    await use(clusterMetaData);
  },
});

export { expect };
