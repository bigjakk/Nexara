/** A refusal's words beside the field it names. */
export function FieldError({ message }: { message: string | undefined }) {
  if (message === undefined) return null;
  return (
    <p role="alert" className="w-full text-sm text-destructive">
      {message}
    </p>
  );
}
