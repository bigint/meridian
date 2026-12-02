"use client"

import { Button, type ButtonProps } from "@/components/ui/button"

// A submit button that asks first and cancels the submit on no. Without
// JavaScript it submits without asking.
export function ConfirmButton({
  message,
  ...props
}: { message: string } & Omit<ButtonProps, "type" | "onClick">) {
  return (
    <Button
      type="submit"
      onClick={(event) => {
        if (!window.confirm(message)) event.preventDefault()
      }}
      {...props}
    />
  )
}
