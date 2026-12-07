import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { toSentence } from "@/lib/text";

export const VariablesAlerts = ({
  error,
  rawErrors,
  listed,
  elsewhere,
  onCancelRaw
}: {
  error?: string;
  rawErrors: string[];
  listed: [string, string[]][];
  elsewhere: boolean;
  onCancelRaw: () => void;
}) => {
  return (
    <>
      {error && (
        <Alert tone="bad">
          <p>{error}</p>
        </Alert>
      )}
      {rawErrors.length > 0 && (
        <Alert tone="bad" title="Meridian didn't read the variables">
          <ul>
            {rawErrors.map((message) => (
              <li key={message}>{message}</li>
            ))}
          </ul>
          <p className="flex flex-wrap items-center gap-2">
            Write each variable as NAME=value, or go back to the table as it was
            before these edits.
            <Button type="button" size="small" onClick={onCancelRaw}>
              Back to the table
            </Button>
          </p>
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
