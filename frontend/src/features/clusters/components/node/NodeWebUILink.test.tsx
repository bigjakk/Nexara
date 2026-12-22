import { expect, it } from "vitest";
import { screen } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { NodeWebUILink } from "./NodeWebUILink";

// An IPv6 address is bracketed in a URL, and a node with no address yet has no link.
it.each([
  ["192.0.2.10", "https://192.0.2.10:8006/"],
  ["2001:db8::10", "https://[2001:db8::10]:8006/"],
  ["", undefined],
])("links address %j to %j", (address, href) => {
  renderWithProviders(<NodeWebUILink nodeName="pve-01" address={address} />);
  expect(
    screen.queryByRole("link", { name: "Web UI" })?.getAttribute("href"),
  ).toBe(href);
});
