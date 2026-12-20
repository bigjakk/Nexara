import { expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import { DatastoreOptionDialog } from "./DatastoreOptionDialogs";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// A version read that lands after the configuration's still decides what an unset mode is: before
// PBS 4.0.2 legacy mail, so the editor shows no change the user never made.
it("takes an unset notification mode from a version read that lands late", async () => {
  let answerVersion: (v: unknown) => void = () => undefined;
  vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
    String(path).endsWith("/node-status")
      ? new Promise((resolve) => {
          answerVersion = resolve;
        })
      : Promise.resolve({ digest: "d1" }),
  );
  renderWithProviders(
    <DatastoreOptionDialog
      pbsId="p1"
      store="datastore01"
      editor="notifications"
      onClose={() => undefined}
    />,
  );
  expect(
    await screen.findByLabelText("Use global notification settings"),
  ).toBeChecked();
  answerVersion({ version: "3.3", release: "0" });
  expect(
    await screen.findByLabelText("Use sendmail to send an email (legacy)", {
      selector: "input:checked",
    }),
  ).toBeInTheDocument();
});
