import { expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { VerifyJobDialog } from "./VerifyJobDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// A datastore picker marks one in maintenance with a wrench and the mode in
// words (DataStoreSelector.js), and a removable one not mounted (NavigationTree.js).
it.each([
  {
    datastore: {
      store: "datastore01",
      maintenance: 'type=read-only,message="disk swap"',
    },
    text: "Read only: disk swap",
    wrench: true,
  },
  {
    datastore: { store: "datastore01", "mount-status": "notmounted" },
    text: "Not mounted",
    wrench: false,
  },
])(
  "shows $text beside the datastore it picks",
  async ({ datastore, text, wrench }) => {
    const user = setupUser();
    vi.mocked(apiClient.list).mockImplementation((path: string) =>
      Promise.resolve(
        path === "/api/v1/pbs-servers/pbs-1/datastores"
          ? [datastore, { store: "datastore02" }]
          : [],
      ),
    );
    vi.mocked(apiClient.get).mockResolvedValue({});
    renderWithProviders(
      <VerifyJobDialog pbsId="pbs-1" jobId={null} onClose={vi.fn()} />,
    );

    await user.click(
      await screen.findByRole("combobox", { name: "Datastore" }),
    );
    const option = await screen.findByRole("option", { name: /^datastore01/ });
    expect(option).toHaveTextContent(text);
    expect(within(option).queryByLabelText("Maintenance") !== null).toBe(
      wrench,
    );
    // The name is never cut to a share of the option's width, and a long
    // maintenance message truncates before the name does.
    const name = within(option).getByText("datastore01");
    expect(name).toHaveClass("max-w-full", "shrink-0");
    if (wrench) expect(within(option).getByText(text)).toHaveClass("truncate");
  },
);
