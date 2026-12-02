import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient } from "@/lib/api-client";
import type { PBSServer } from "@/features/backup/types/backup";
import { SameServerBadge } from "./SameServerBadge";
import { sameServerNames } from "../lib/same-server";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const server = (id: string, name: string, instance_id: string): PBSServer => ({
  id,
  name,
  api_url: "https://192.0.2.20:8007",
  token_id: "nexara@pbs!token01",
  tls_fingerprint: "",
  cluster_id: null,
  instance_id,
  created_at: "",
  updated_at: "",
});

const SERVERS = [
  server("a", "pbs01", "id-01"),
  server("b", "pbs02", "id-01"),
  server("c", "pbs03", "id-02"),
  server("d", "pbs04", ""),
  server("e", "pbs05", ""),
];

beforeEach(() => {
  vi.clearAllMocks();
});

describe("sameServerNames", () => {
  it.each([
    { id: "a", want: ["pbs02"] },
    { id: "b", want: ["pbs01"] },
    { id: "c", want: [] },
    // Two servers whose id is not read yet are not twins.
    { id: "d", want: [] },
  ])("$id is the same PBS as $want", ({ id, want }) => {
    const self = SERVERS.find((s) => s.id === id) as PBSServer;
    expect(sameServerNames(self, SERVERS)).toEqual(want);
  });
});

describe("SameServerBadge", () => {
  it("shows on both servers that share an instance id, and on no other", async () => {
    vi.mocked(apiClient.list).mockResolvedValue(SERVERS);
    renderWithProviders(
      <>
        <SameServerBadge server={SERVERS[0] as PBSServer} />
        <SameServerBadge server={SERVERS[1] as PBSServer} />
        <SameServerBadge server={SERVERS[2] as PBSServer} />
      </>,
    );
    expect(await screen.findByText("Same PBS as pbs02")).toBeInTheDocument();
    expect(screen.getByText("Same PBS as pbs01")).toBeInTheDocument();
    expect(screen.getAllByText(/Same PBS as/)).toHaveLength(2);
  });
});
