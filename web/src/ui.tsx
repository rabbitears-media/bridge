// The admin's own components, written out here because the module ships no code of the admin's.
import { cloneElement, type ReactElement, type ReactNode, useId } from "react";

/** A titled section: its title on the page, above a card holding the rest. */
export function Card({
  title,
  tag,
  children,
}: {
  title: string;
  tag?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <section className="group" aria-label={title}>
      <h2>
        {title}
        <span className="count"></span>
        {tag}
      </h2>
      <div className="card">{children}</div>
    </section>
  );
}

/** A label, its control (given an id here), and an optional hint beneath. */
export function Field({
  label,
  hint,
  children,
}: {
  label: string;
  hint?: string;
  children: ReactElement<{ id?: string }>;
}) {
  const id = useId();
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      {cloneElement(children, { id })}
      {hint ? <span className="sub hint">{hint}</span> : null}
    </div>
  );
}

/** A form's error, announced as it appears; hidden while there is none. */
export function ErrorLine({ message }: { message?: string }) {
  return (
    <p className="err" role="alert" hidden={!message}>
      {message}
    </p>
  );
}
