import { readFileSync, writeFileSync } from 'fs';
import { template } from 'lodash';
import moment from 'moment';
import path from 'path';
import type {
  FullConfig,
  FullResult,
  Reporter,
  Suite,
  TestCase,
  TestResult,
} from '@playwright/test/reporter';
import { evaluateSkips, type SkippedTest } from './skipGate';

interface TestTableRow {
  provider: string;
  project: string;
  title: string;
  tags: string;
  statusEmoji: string;
}

interface FailedTestDetail {
  provider: string;
  project: string;
  title: string;
  tags: string;
  fileLocation: string;
  errorMessage: string;
  snippet: string | null;
}

interface RelationshipTestData {
  kind: string;
  type: string;
  subType: string;
  from: string;
  to: string;
  model: string;
  designName: string;
  status: string;
}

class MyReporter implements Reporter {
  introMessage = '';
  totalTests = '';
  expectedTest = '';
  testTableData: TestTableRow[] = [];
  failedTestDetails: FailedTestDetail[] = [];
  relationshipTestData: RelationshipTestData[] = [];
  skippedTests: SkippedTest[] = [];
  seenRelationships = new Set<string>();
  passed = 0;
  failed = 0;
  skipped = 0;
  flaky = 0;
  countLog = 1;

  onBegin(_config: FullConfig, suite: Suite): void {
    this.introMessage = `- Testing started at: ${moment().format('MMMM Do YYYY, h:mm:ss a')}`;
    this.totalTests = `- Total test cases: ${suite.allTests().length}`;
  }

  onStdOut(chunk: string | Buffer, _test: TestCase, _result: TestResult): void {
    const text = chunk.toString('utf-8');
    process.stdout.write(text);
  }

  onStdErr(chunk: string | Buffer, _test: TestCase, _result: TestResult): void {
    const text = chunk.toString('utf-8');
    process.stderr.write(text);
  }

  onTestEnd(test: TestCase, result: TestResult): void {
    const status = test.outcome();
    if (status === 'skipped') {
      this.skippedTests.push({ title: test.title, tags: test.tags });
    }
    const project = test.parent?.project()?.name ?? 'Unknown';
    const projectUse = test.parent?.project()?.use as { provider?: string } | undefined;
    const provider = projectUse?.provider || 'Unknown';

    this.displayLogs(project, test.title, test.tags, status, result);
    this.addTestTable(
      project,
      provider,
      test.title,
      test.tags,
      status,
      result.retry,
      test.retries,
      result,
    );

    // Process relationship annotations if present
    const relationshipAnnotations =
      test.annotations?.filter((a) => a.type === 'relationship') || [];
    for (const annotation of relationshipAnnotations) {
      try {
        if (!annotation.description) {
          continue;
        }
        const data = JSON.parse(annotation.description) as RelationshipTestData;
        this.collectRelationshipData(data);
      } catch {
        // Skip invalid annotations
      }
    }
  }

  collectRelationshipData(data: RelationshipTestData): void {
    // Create a unique key for deduplication
    const key = `${data.kind}|${data.type}|${data.subType}|${data.from}|${data.to}|${data.model}|${data.designName}`;

    // Skip if we've already seen this relationship
    if (this.seenRelationships.has(key)) {
      return;
    }
    this.seenRelationships.add(key);
    this.relationshipTestData.push(data);
  }

  buildRelationshipTestTable(): string {
    // Sort by kind, type, subType, model, from, to
    this.relationshipTestData.sort((a, b) => {
      return (
        a.kind.localeCompare(b.kind) ||
        a.type.localeCompare(b.type) ||
        a.subType.localeCompare(b.subType) ||
        a.model.localeCompare(b.model) ||
        a.from.localeCompare(b.from) ||
        a.to.localeCompare(b.to)
      );
    });

    let table = `| Kind | Type | SubType | From | To | Model | Design Name | Status |
| :---: | :---: | :---: | :---: | :---: | :---: | :--- | :---: |`;

    for (const data of this.relationshipTestData) {
      const statusEmoji = data.status === 'pass' ? '✅' : '❌';
      table += `\n| ${data.kind} | ${data.type} | ${data.subType} | ${data.from} | ${data.to} | ${data.model} | ${data.designName} | ${statusEmoji} |`;
    }

    return table;
  }

  buildTestTable(): string {
    // Sort by provider, then by project, then by title
    this.testTableData.sort((a, b) => {
      return (
        a.provider.localeCompare(b.provider) ||
        a.project.localeCompare(b.project) ||
        a.title.localeCompare(b.title)
      );
    });

    let table = `| Test | Provider | Browser | Test Case | Tags | Result |
| :---: | :---: | :---: | :--- | :---: | :---: |`;

    let count = 1;
    for (const row of this.testTableData) {
      table += `\n| ${count} | ${row.provider} | ${row.project} | ${row.title} | ${row.tags} | ${row.statusEmoji} |`;
      count++;
    }

    return table;
  }

  buildFailedTestDetails(): string {
    if (this.failedTestDetails.length === 0) {
      return '';
    }

    let details = '';
    for (const failedTest of this.failedTestDetails) {
      const escapedTitle = failedTest.title.replace(/[|]/g, '\\|');
      details += `
<details>
<summary>❌ ${escapedTitle} (${failedTest.provider} - ${failedTest.project})</summary>

**File Location:** \`${failedTest.fileLocation}\`

**Error Message:**
\`\`\`
${failedTest.errorMessage}
\`\`\`

${failedTest.snippet ? `**Code Snippet:**\n\`\`\`\n${failedTest.snippet}\n\`\`\`` : ''}

</details>
`;
    }
    return details;
  }

  async onEnd(result: FullResult): Promise<void> {
    const message = await this.buildMessage(result);

    try {
      writeFileSync('test-report.md', message);
    } catch (e) {
      console.log('Cannot write test reporter ', e);
    }

    // Skip-budget gate (#26628): in CI, a required-in-CI test that skipped
    // or any skip outside the explicit allowlist fails the run, so green
    // cannot mean "the core flows never ran". The report above is written
    // first so the artifact still shows the run that the gate rejected.
    // process.exit, not throwing or exitCode: Playwright logs a reporter
    // throw as "Error in reporter" and overwrites exitCode, exiting 0
    // either way, which would leave this gate decorative. This reporter is
    // listed last in playwright.config.ts so the Allure and HTML reporters
    // finish their onEnd before this can exit. A non-zero exit fails the
    // Playwright step, which the workflow's outcome gate then turns into a
    // failed job. Local runs keep self-skipping freely.
    if (process.env.CI) {
      const violations = evaluateSkips(this.skippedTests);
      if (violations.length > 0) {
        console.error(
          `E2E skip-budget gate failed:\n${violations.map((v) => `- ${v}`).join('\n')}`,
        );
        process.exit(1);
      }
    }
  }

  displayLogs(
    project: string,
    title: string,
    tags: string[],
    status: ReturnType<TestCase['outcome']>,
    result: TestResult,
  ): void {
    const allTags = tags.map((item) => item.replace('@', '')).join(', ');

    const logs = `${
      this.countLog
    }. Project: ${project}, Test: ${title}, Status: ${this.getStatusEmoji(
      tags,
      status,
    )}, Tags: ${allTags} ${
      status === 'unexpected' && result.error !== undefined
        ? '\nFile Location: ' +
          (result.error.location?.file ?? 'Not Found') +
          '\n' +
          (result.error?.snippet ?? 'No snippet') +
          '\n' +
          (result.error?.message ?? 'No message')
        : ''
    }\n`;

    process.stdout.write(logs);

    this.countLog++;
  }

  addTestTable(
    project: string,
    provider: string,
    title: string,
    tags: string[],
    status: ReturnType<TestCase['outcome']>,
    retry: number,
    retries: number,
    result: TestResult,
  ): void {
    this.countTestStatus(tags, status, retry, retries);

    const lastRetriesRun = retry === retries;
    const isFail = status === 'unexpected';
    const isSkipped = status === 'skipped';
    const isUnstableTest = tags.includes('@unstable');

    // Skip intermediate retry attempts for failed tests
    if ((isFail || isSkipped) && !lastRetriesRun) {
      return;
    }

    // For flaky unstable tests that failed, skip intermediate retries
    if (isUnstableTest && isFail && !lastRetriesRun) {
      return;
    }

    const allTags = tags.map((item) => item.replace('@', '')).join(', ');
    const statusEmoji = this.getStatusEmoji(tags, status);

    // Add to test table data for sorting
    this.testTableData.push({
      provider: provider,
      project: project,
      title: title,
      tags: allTags,
      statusEmoji: statusEmoji,
    });

    // Collect failed test details for collapsible section
    if (isFail && lastRetriesRun && !isUnstableTest && result.error) {
      this.failedTestDetails.push({
        provider: provider,
        project: project,
        title: title,
        tags: allTags,
        fileLocation: result.error.location?.file ?? 'Not Found',
        errorMessage: result.error.message ?? 'No error message available',
        snippet: result.error.snippet ?? null,
      });
    }
  }

  countTestStatus(
    tags: string[],
    status: ReturnType<TestCase['outcome']>,
    retry: number,
    retries: number,
  ): void {
    const lastRetriesRun = retry === retries;
    const isFail = status === 'unexpected';
    const isSkipped = status === 'skipped';
    const isFlaky = status === 'flaky';

    const isUnstableTest = tags.includes('@unstable');

    if (status === 'expected') {
      this.passed++;
      return;
    }
    if (isFlaky || (isUnstableTest && isFail)) {
      this.flaky++;
      return;
    }
    if (isFail && lastRetriesRun && !isUnstableTest) {
      this.failed++;
      return;
    }
    if (isSkipped && lastRetriesRun && !isUnstableTest) {
      this.skipped++;
      return;
    }
  }

  getStatusEmoji(tags: string[], status: ReturnType<TestCase['outcome']>): string {
    const isFlakyTest = tags.includes('@unstable');

    if (status === 'expected') {
      return '✅';
    }
    if (status === 'unexpected' && !isFlakyTest) {
      return '❌';
    }
    if (status === 'flaky' || isFlakyTest) {
      return '⚠️';
    }
    if (status === 'skipped') {
      return '➖';
    }
    return '➖';
  }

  async buildMessage(result: FullResult): Promise<string> {
    const duration = moment.duration(result.duration, 'milliseconds');
    const minutes = Math.floor(duration.asMinutes());
    const seconds = duration.seconds();
    const templateStr = readFileSync(path.join(__dirname, 'reporterSummary.md'), 'utf8');
    return template(templateStr)({
      introMessage: this.introMessage,
      minutes,
      seconds,
      passed: this.passed,
      failed: this.failed,
      flaky: this.flaky,
      skipped: this.skipped,
      totalTests: this.totalTests,
      testTable: this.buildTestTable(),
      failedTestDetails: this.buildFailedTestDetails(),
      failedTestCount: this.failedTestDetails.length,
      relationshipTestTable: this.buildRelationshipTestTable(),
      relationshipTestCount: this.relationshipTestData.length,
    });
  }
}

export default MyReporter;
