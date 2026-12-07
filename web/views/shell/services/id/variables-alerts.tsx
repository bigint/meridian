import { Alert } from "@/components/ui/alert";
import { toSentence } from "@/lib/text";

export const VariablesAlerts = ({
  error,
  listed,
  elsewhere
}: {
  error?: string;
  listed: [string, string[]][];
  elsewhere: boolean;
}) => {
  return (
    <>
      {error && (
        <Alert tone="bad">
          <p>{error}</p>
        </Alert>
      )}
      {listed.length > 0 && (
        <Alert tone="bad" title="Meridian didn't save the variables">
          <ul>
            {listed.map(([key, messages]) => (
              <li key={key}>
                {key.replace(/^vars\./, "")} {toSentence(messages)}
              </li>
            ))}
          </ul>
        </Alert>
      )}

      {elsewhere && (
        <Alert tone="warn" title="Changed elsewhere">
          <p>
            The saved variables changed since this page read them. Saving
            replaces them with what is here.
          </p>
        </Alert>
      )}
    </>
  );
};
