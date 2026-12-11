import { Card, CardContent, styled } from '@sistent/sistent';
import { UnControlled as CodeMirror } from '../../general/CodeMirror';

export const CodeMirrorWrapper = styled('div')(() => ({
  '& .cm-editor': {
    minHeight: '300px',
    height: '54vh',
  },
}));

export default function CodeEditor({ yaml, saveCodeEditorChanges, onChange }) {
  return (
    <Card elevation={0}>
      <CardContent>
        <CodeMirrorWrapper>
          <CodeMirror
            value={yaml}
            options={{
              theme: 'material',
              lineNumbers: true,
              lineWrapping: true,
              gutters: ['CodeMirror-lint-markers'],
              // Show YAML parse errors inline, at the line they occur, instead of
              // interrupting typing with notifications (#25360).
              lint: true,
              mode: 'text/x-yaml',
            }}
            onChange={(a, b, c) => {
              onChange(a, b, c);
            }}
            onBlur={(a) => saveCodeEditorChanges(a)}
          />
        </CodeMirrorWrapper>
      </CardContent>
    </Card>
  );
}
