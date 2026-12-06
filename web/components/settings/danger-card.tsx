import { ConfirmButton } from "@/components/confirm-button";
import { Card, CardBody, CardHeader } from "@/components/ui/card";

// DangerCard is a settings page's card for the one change that cannot be
// taken back: what it does, and the button that asks before doing it.
// Anything above the line, a warning, comes as children. typeToConfirm,
// the record's name, makes the yes wait for it to be typed: for deleting a
// project, a service or a server.
export const DangerCard = ({
  id,
  title,
  what,
  detail,
  confirm,
  confirmDetail,
  typeToConfirm,
  button,
  pending,
  onConfirm,
  children
}: {
  id: string;
  title: string;
  // The line's own heading, e.g. "Remove web-1".
  what: string;
  detail: React.ReactNode;
  // The question the button asks first.
  confirm: string;
  // What follows from it, under the question.
  confirmDetail?: React.ReactNode;
  typeToConfirm?: string;
  button: string;
  pending: boolean;
  onConfirm: () => void;
  children?: React.ReactNode;
}) => {
  return (
    <Card
      as="section"
      id={id}
      aria-labelledby={`h-${id}`}
      className="min-w-0"
      danger
    >
      <CardHeader id={`h-${id}`} title={title} />
      <CardBody>
        {children}
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="min-w-60 flex-1">
            <div className="font-medium">{what}</div>
            <div className="text-xs text-ink-muted">{detail}</div>
          </div>
          <ConfirmButton
            message={confirm}
            detail={confirmDetail}
            typeToConfirm={typeToConfirm}
            variant="danger"
            disabled={pending}
            onConfirm={onConfirm}
          >
            {button}
          </ConfirmButton>
        </div>
      </CardBody>
    </Card>
  );
};
