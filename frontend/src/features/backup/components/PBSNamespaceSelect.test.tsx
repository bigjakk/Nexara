import { expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { fill } from "@/test/user";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { PBSNamespaceSelect } from "./PBSNamespaceSelect";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

// A datastore whose namespaces cannot be listed (a token PBS refuses, a PBS
// before 2.2) still takes one: it is typed.
it("asks for the namespace as text when it cannot list them", async () => {
  vi.mocked(apiClient.list).mockRejectedValue(
    new ApiClientError(403, { error: "forbidden", message: "Forbidden" }),
  );
  const onChange = vi.fn();
  renderWithProviders(
    <PBSNamespaceSelect
      id="ns"
      pbsId="pbs-1"
      store="datastore01"
      value=""
      onChange={onChange}
    />,
  );

  expect(
    await screen.findByText("Could not list the namespaces; type one."),
  ).toBeInTheDocument();
  fill(screen.getByRole("textbox"), "ns01/ns02");
  expect(onChange).toHaveBeenCalledWith("ns01/ns02");
  expect(apiClient.list).toHaveBeenCalledWith(
    "/api/v1/pbs-servers/pbs-1/datastores/datastore01/namespaces",
  );
});
