import { downloadFileFromContent } from './fileDownloader';
import assert from 'node:assert';

// Mocking browser APIs for node environment
global.Blob = class {
  constructor(content, options) {
    this.content = content;
    this.type = options?.type;
  }
};
global.URL = {
  createObjectURL: () => 'blob:mock',
  revokeObjectURL: () => {},
};
global.document = {
  createElement: () => ({
    setAttribute: () => {},
    click: () => {},
    remove: () => {},
  }),
};

console.log('Running live tests for fileDownloader guards...');

// Test 1: Guard against empty/null content in downloadFileFromContent
try {
  downloadFileFromContent('', 'test.json', 'application/json');
  console.error('Test 1 Failed: Should have thrown error for empty content');
} catch (e) {
  assert.strictEqual(e.message, 'Cannot download empty content');
  console.log('Test 1 Passed: Guarded empty content');
}

console.log('Live tests completed.');
