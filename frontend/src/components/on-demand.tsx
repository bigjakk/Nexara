import { useEffect, useState, type ComponentType } from "react";

/**
 * A component whose code is fetched when it is first drawn, as React.lazy's is,
 * or before that by `fetchAhead`. `Wait` is drawn until it is here, by state
 * rather than Suspense: React keeps a Suspense fallback up for 300 ms at least,
 * several times what code takes that the browser holds already.
 *
 * Code that cannot be fetched is thrown to the error boundary around the
 * component, and asked for again when that is reset.
 */
export function onDemand(
  load: () => Promise<ComponentType>,
  Wait: ComponentType,
): ComponentType & { fetchAhead: () => void } {
  let Loaded: ComponentType | undefined;
  let loading: Promise<void> | undefined;
  const fetchCode = () =>
    (loading ??= load().then(
      (component) => {
        Loaded = component;
      },
      (error: unknown) => {
        loading = undefined;
        throw error;
      },
    ));

  function OnDemand() {
    const [, setHere] = useState(Loaded !== undefined);
    const [failure, setFailure] = useState<Error>();
    useEffect(() => {
      let gone = false;
      fetchCode().then(
        () => {
          if (!gone) setHere(true);
        },
        (error: unknown) => {
          if (!gone) setFailure(error as Error);
        },
      );
      return () => {
        gone = true;
      };
    }, []);
    if (failure) throw failure;
    return Loaded ? <Loaded /> : <Wait />;
  }

  return Object.assign(OnDemand, {
    // A failure is met again, and shown, where the component is drawn.
    fetchAhead: () => void fetchCode().catch(() => undefined),
  });
}
