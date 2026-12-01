"use client"

// A submit button that asks first and cancels the submit on no. Without
// JavaScript it submits without asking, as the Rails page does.
export function ConfirmButton({
  message,
  className,
  children,
}: {
  message: string
  className?: string
  children: React.ReactNode
}) {
  return (
    <button
      type="submit"
      className={className}
      onClick={(event) => {
        if (!window.confirm(message)) event.preventDefault()
      }}
    >
      {children}
    </button>
  )
}
