"use client";

import { Button, type ButtonProps } from "@/components/ui/button";

// A button that asks first, and does what it does only on yes.
export const ConfirmButton = ({
  message,
  onConfirm,
  ...props
}: { message: string; onConfirm: () => void } & Omit<
  ButtonProps,
  "type" | "onClick"
>) => {
  return (
    <Button
      type="button"
      onClick={() => {
        if (window.confirm(message)) onConfirm();
      }}
      {...props}
    />
  );
};
