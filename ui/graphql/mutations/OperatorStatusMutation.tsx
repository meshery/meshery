import { graphql, commitMutation } from 'react-relay';
import { createRelayEnvironment } from 'lib/relayEnvironment';

interface OperatorStatusVariables {
  status: string;
  contextID: string;
}

/**
 * Requests a Meshery Operator install or removal through the
 * `changeOperatorStatus` GraphQL mutation.
 *
 * The resolver accepts the request synchronously and performs the Helm
 * install/uninstall asynchronously, so resolving means "accepted", not
 * "deployed". Callers that need the live outcome re-read the operator
 * status instead of trusting this response.
 *
 * Returns a promise that resolves with the mutation response and rejects
 * when the request fails, so callers can drive loading, success and
 * failure UI. Previously this helper was fire-and-forget and swallowed
 * errors with `console.log`, leaving callers with no way to reset a
 * spinner or surface a failure.
 */
export default function changeOperatorState(variables: OperatorStatusVariables): Promise<unknown> {
  const environment = createRelayEnvironment({});
  const vars = { input: { targetStatus: variables.status, contextID: variables.contextID } };

  const operatorStatusMutation = graphql`
    mutation OperatorStatusMutation($input: OperatorStatusInput) {
      operatorStatus: changeOperatorStatus(input: $input)
    }
  `;

  return new Promise((resolve, reject) => {
    commitMutation(environment, {
      mutation: operatorStatusMutation,
      variables: vars,
      // Relay reports server-side (GraphQL) failures through onCompleted's
      // errors argument rather than onError, which is for transport
      // failures only. Treat a non-empty errors list as a rejection so
      // callers surface it instead of polling for an install that was
      // refused.
      onCompleted: (response, errors) => {
        if (errors && errors.length > 0) {
          reject(new Error(errors[0]?.message ?? 'Failed to change the Meshery Operator status.'));
          return;
        }
        resolve(response);
      },
      onError: (error) => reject(error),
    });
  });
}
