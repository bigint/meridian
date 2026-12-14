import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardFooter, CardHeader } from "@/components/ui/card";
import { Field } from "@/components/ui/field";
import { onSubmit, problemsOf, useAction } from "@/lib/api/action";
import { useCan } from "@/lib/role";
import { setServerBuilds } from "../../../changes";

export const BuildsCard = ({
  id,
  concurrency
}: {
  id: string;
  concurrency: number;
}) => {
  const writes = useCan("admin");
  const save = useAction({
    run: (form: FormData) => setServerBuilds(id, form),
    done: () => ({ notice: "Builds saved." })
  });
  const { error, errors } = problemsOf(save.error);
  return (
    <Card
      as="section"
      id="builds"
      aria-labelledby="h-builds"
      className="min-w-0"
    >
      <CardHeader id="h-builds" title="Builds" />
      <form onSubmit={onSubmit((fields) => save.mutate(fields))}>
        <fieldset disabled={!writes} className="contents">
          <CardBody>
            {error && (
              <Alert tone="bad">
                <p>{error}</p>
              </Alert>
            )}
            <Field
              label="Builds at once"
              name="build_concurrency"
              errors={errors}
              hint="How many builds this builder runs side by side. They share its CPU, memory and disk."
              className="max-w-56"
            >
              <input
                type="number"
                id="build_concurrency"
                name="build_concurrency"
                className="font-mono"
                min={1}
                step={1}
                inputMode="numeric"
                required
                defaultValue={concurrency}
              />
            </Field>
          </CardBody>
          <CardFooter
            action={
              writes ? (
                <Button
                  type="submit"
                  variant="primary"
                  size="small"
                  disabled={save.isPending}
                >
                  Save
                </Button>
              ) : undefined
            }
          />
        </fieldset>
      </form>
    </Card>
  );
};
