import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import {
  act,
  cleanup,
  fireEvent,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import {
  onlineManager,
  QueryClientProvider,
  useMutation,
  type QueryClient,
} from "@tanstack/react-query";
import { toast } from "sonner";

import { apiClient, ApiClientError } from "@/lib/api-client";
import { createAppQueryClient } from "@/test/app-query-client";
import { deferred } from "@/test/fake-server";
import {
  DENIED,
  SESSION_ENDINGS,
  denied,
  flushInAct,
  signIn,
  signOutForGood,
} from "@/test/save-outcome-kit";
import { createTestQueryClient, renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import type { AccessCapabilities } from "../api/access-queries";
import { AccessUsersSection } from "./AccessUsersSection";

/**
 * The server refuses, with a 409, to disable or delete the account Nexara
 * authenticates with unless ?force=true says so. Each refusal has its own
 * type-to-confirm override, and an edit's must force the EDIT: it once opened
 * the delete's, so saving an edit force-deleted the user. An edit sends only the
 * fields the operator touched. Every confirmation holds, with keyboard focus
 * kept inside it, while its request is in flight: a refusal that arrived after
 * the dialog had gone opened an override over whatever the operator had moved on
 * to. Each override's title names the action it confirms.
 */

// The transport is mocked, not the hooks, so the real queries and mutations
// run and each test asserts the request that would leave the browser.
vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

vi.mock("@/hooks/useAuth", () => ({
  useAuth: () => ({ canManage: () => true }),
}));

// The app's mutation-error net (lib/query-client.ts) toasts through sonner, so
// this one mock sees every toast a run can raise.
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const mockedList = vi.mocked(apiClient.list);
const mockedGet = vi.mocked(apiClient.get);
const mockedPut = vi.mocked(apiClient.put);
const mockedDelete = vi.mocked(apiClient.delete);
const mockedToastError = vi.mocked(toast.error);

const CLUSTER = "cccccccc-0000-0000-0000-000000000005";
const USERS_URL = `/api/v1/clusters/${CLUSTER}/access/users`;
// The account Nexara authenticates as, by its documented default name.
const OWN = "nexara@pve";
const OWN_URL = `${USERS_URL}/nexara%40pve`;
// The detail read's cache key, to see what state the query is in.
const OWN_KEY = ["clusters", CLUSTER, "access", "users", OWN];

// Another account, for an edit opened while a save of Nexara's own is still out.
const OTHER = "alice@pve";
const OTHER_URL = `${USERS_URL}/alice%40pve`;

// An API token of that account, by the id the section shows it under.
const TOKEN = "token01";
const FULL_TOKEN = `${OWN}!${TOKEN}`;
const TOKENS_URL = `${OWN_URL}/tokens`;
const TOKEN_URL = `${TOKENS_URL}/${TOKEN}`;

// Each override's title names the action it confirms. They end alike, which
// ANY_OVERRIDE matches, for asserting that none of them is open.
const EDIT_TITLE = "Saving this edit can cut off Nexara's access";
const DELETE_TITLE = "Deleting this user can cut off Nexara's access";
const REVOKE_TITLE = "Revoking this token can cut off Nexara's access";
const REGENERATE_TITLE = "Regenerating this token can cut off Nexara's access";
const ANY_OVERRIDE = /can cut off Nexara's access$/;
// Worded as guardSelfCredential (internal/api/handlers/access.go) words it.
const REFUSAL =
  "This is the user nexara@pve Nexara uses to reach this cluster. " +
  "Continuing can cut Nexara off, or take away permissions it relies on, " +
  "until its credentials are updated in Nexara or the change is undone in " +
  "Proxmox. Retry with force=true to proceed anyway.";

// The edit saveDisabled makes: the account disabled, and nothing else because
// nothing else was touched.
const DISABLE = { enable: false };
// What a gateway failure reads as, wherever a test needs one.
const UNREACHABLE = "Failed to connect to Proxmox";
// The toast for a save of Nexara's own account that fails once its dialog is
// gone. It names the account, because it can land on another page or over the
// Edit dialog of another account.
function savingFailed(message: string): string {
  return `Saving ${OWN} failed: ${message}`;
}
// The toast for a refusal that had an override, once its dialog is gone: what
// became of the edit, and what to do, with none of the server's words — they
// end in "Retry with force=true to proceed anyway", which cannot be acted on
// from a toast.
const SAVING_REFUSED = `Saving ${OWN} was refused, and nothing was changed, because it could cut Nexara off from the cluster. To go ahead anyway, do it again and confirm the override that is then offered.`;

const capabilities: AccessCapabilities = {
  loading: false,
  canModifyUsers: true,
  canModifyRoles: true,
  canModifyACL: true,
  canModifyRealms: true,
};

let user: UserEvent;

function refused(): ApiClientError {
  return new ApiClientError(409, {
    error: "self_credential_conflict",
    message: REFUSAL,
  });
}

function unreachable(): ApiClientError {
  return new ApiClientError(502, {
    error: "Bad Gateway",
    message: UNREACHABLE,
  });
}

/** A save that stays out until the test settles it: the next PUT answers with this. */
function holdNextPut() {
  const request = deferred<unknown>();
  mockedPut.mockReturnValueOnce(request.promise);
  return request;
}

/** Renders the section on `qc`, and hands it back to read queries again. */
function renderOn(qc: QueryClient): QueryClient {
  renderWithProviders(
    <AccessUsersSection clusterId={CLUSTER} capabilities={capabilities} />,
    { client: qc, router: false },
  );
  return qc;
}

/** Renders the section, and hands back its client to read queries again. */
function renderSection(): QueryClient {
  return renderOn(createTestQueryClient({ keepCache: true }));
}

/** renderSection, on the app's own kind of client (test/app-query-client.ts). */
function renderSectionOnAppClient(): QueryClient {
  return renderOn(createAppQueryClient());
}

/** Opens Edit on Nexara's own account and returns its dialog. */
async function openEdit(): Promise<HTMLElement> {
  await user.click(await screen.findByRole("button", { name: `Edit ${OWN}` }));
  return screen.findByRole("dialog", { name: `Edit ${OWN}` });
}

/**
 * Opens Edit on Nexara's own account, unticks "Account enabled" and saves.
 * Returns the edit dialog, which an override hides from role queries.
 */
async function saveDisabled(): Promise<HTMLElement> {
  const edit = await openEdit();
  await user.click(
    await within(edit).findByRole("checkbox", { name: "Account enabled" }),
  );
  await user.click(within(edit).getByRole("button", { name: "Save" }));
  return edit;
}

/**
 * The override with that title, once open, with what it asks for typed into it:
 * the user id unless told otherwise.
 */
async function typedOverride(title: string, typed = OWN) {
  const confirm = await screen.findByRole("dialog", { name: title });
  fill(
    within(confirm).getByRole("textbox", { name: "Confirmation text" }),
    typed,
  );
  // Radix listens for a click outside a layer only once a timer has fired, so
  // that the click that opened it is not one. Typing took that long.
  await flushInAct();
  return confirm;
}

/**
 * Asserts that no override is open. It looks at hidden elements too: Radix hides
 * everything outside the topmost modal from role queries, and an override is
 * spared that only while the aria-live region of the CopyableName inside it
 * keeps it visible, which no assertion here should depend on.
 */
function expectNoOverride(why?: string) {
  expect(
    screen.queryByRole("dialog", { name: ANY_OVERRIDE, hidden: true }),
    why,
  ).toBeNull();
}

/**
 * The override's action, whatever it is labelled: its one <button> that is
 * neither Cancel nor Close (the user id it shows is a span[role=button]).
 */
function overrideAction(confirm: HTMLElement): HTMLElement {
  return within(confirm).getByRole("button", {
    name: (name, el) =>
      el.tagName === "BUTTON" && name !== "Cancel" && name !== "Close",
  });
}

/**
 * The backdrop behind a dialog. Radix portals it in just before the dialog's
 * own element, and a click on it is a click outside the dialog.
 */
function backdropOf(dialog: HTMLElement): HTMLElement {
  const backdrop = dialog.previousElementSibling;
  if (!(backdrop instanceof HTMLElement)) {
    throw new Error("the dialog has no backdrop before it");
  }
  return backdrop;
}

/**
 * The ways out of an open dialog other than its own buttons. Each is tried on
 * an override both with nothing in flight, where it has to close it, and while
 * its request is, where it has to be ignored: a dismissal that never reached the
 * dialog would pass the second without proving anything.
 */
const DISMISSALS: [
  name: string,
  dismiss: (dialog: HTMLElement) => Promise<void>,
][] = [
  [
    "Escape",
    async () => {
      await user.keyboard("{Escape}");
    },
  ],
  [
    "a click outside it",
    async (dialog) => {
      await user.click(backdropOf(dialog));
    },
  ],
  [
    "its Close button",
    async (dialog) => {
      await user.click(within(dialog).getByRole("button", { name: "Close" }));
    },
  ],
];

/**
 * Where focus goes once a click on an override's backdrop has dropped it to the
 * page: the keys that carry it on from there and, by focusing them, the form's
 * own Close and Cancel, where a browser puts it on Shift+Tab. user-event treats
 * a page with nothing focused as the top of the document, so its Shift+Tab
 * lands on the last element, not the one before the backdrop; what the trap does
 * about it is the same whichever way focus arrives.
 */
const ESCAPES: [name: string, escape: (form: HTMLElement) => Promise<void>][] =
  [
    [
      "Shift+Tab",
      async () => {
        await user.tab({ shift: true });
      },
    ],
    [
      "Tab",
      async () => {
        await user.tab();
      },
    ],
    [
      "focus landing on the form's Close button",
      (form) => {
        within(form)
          .getByRole("button", { name: "Close", hidden: true })
          .focus();
        return Promise.resolve();
      },
    ],
    [
      "focus landing on the form's Cancel button",
      (form) => {
        within(form)
          .getByRole("button", { name: "Cancel", hidden: true })
          .focus();
        return Promise.resolve();
      },
    ],
  ];

beforeEach(() => {
  user = setupUser();
  vi.resetAllMocks();
  mockedList.mockImplementation((path: string) => {
    if (path === USERS_URL) {
      return Promise.resolve([
        { userid: OWN, enable: true, comment: "service account" },
      ]);
    }
    if (path === TOKENS_URL) {
      return Promise.resolve([{ userid: OWN, tokenid: TOKEN, privsep: true }]);
    }
    return Promise.resolve([]);
  });
  mockedGet.mockImplementation((path: string) =>
    path === OWN_URL
      ? Promise.resolve({
          userid: OWN,
          enable: true,
          comment: "service account",
        })
      : Promise.reject(new Error(`unexpected GET ${path}`)),
  );
  mockedPut.mockResolvedValue({ status: "ok" });
  mockedDelete.mockResolvedValue(undefined);
});

describe("an edit refused as Nexara's own credential", () => {
  // On the app's own client, so that the net that toasts a failed mutation is
  // there to stay silent: the refusal has its own override to answer it.
  it("asks to Save Anyway with the server's reason and no toast, holds it while the forced edit is in flight, and sends the edit again with force, never a DELETE", async () => {
    const forced = deferred<unknown>();
    mockedPut
      .mockRejectedValueOnce(refused())
      .mockReturnValueOnce(forced.promise);
    renderSectionOnAppClient();

    await saveDisabled();
    const confirm = await screen.findByRole("dialog", { name: EDIT_TITLE });
    expect(within(confirm).getByText(REFUSAL)).toBeInTheDocument();
    expect(
      within(confirm).queryByRole("button", { name: "Delete user" }),
    ).toBeNull();
    const saveAnyway = within(confirm).getByRole("button", {
      name: "Save anyway",
    });
    expect(saveAnyway).toBeDisabled();
    // The net runs before a failure reaches the component's own handler, so
    // with the override on screen, a toast that was coming has come.
    expect(mockedToastError).not.toHaveBeenCalled();
    expect(mockedPut.mock.calls).toEqual([[OWN_URL, DISABLE]]);

    await typedOverride(EDIT_TITLE);
    await user.click(saveAnyway);
    expect(
      await within(confirm).findByRole("button", { name: "Working..." }),
    ).toBeDisabled();

    forced.resolve({ status: "ok" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(mockedDelete).not.toHaveBeenCalled();
    expect(mockedPut.mock.calls).toEqual([
      [OWN_URL, DISABLE],
      [`${OWN_URL}?force=true`, DISABLE],
    ]);
  });

  it("re-sends the edit as it was refused, not the form as read again since", async () => {
    mockedPut.mockRejectedValueOnce(refused());
    const qc = renderSection();

    // Two fields touched and one not: a note added, the account disabled, and
    // the e-mail left as it was.
    const edit = await openEdit();
    fill(
      await within(edit).findByRole("textbox", { name: "Comment" }),
      "retired",
    );
    await user.click(
      within(edit).getByRole("checkbox", { name: "Account enabled" }),
    );
    await user.click(within(edit).getByRole("button", { name: "Save" }));
    const confirm = await typedOverride(EDIT_TITLE);
    // The account's e-mail changes elsewhere and is read again while the
    // override is open; the form, where it was left untouched, follows, and
    // the two fields the operator did touch stay as they set them.
    mockedGet.mockImplementation((path: string) =>
      path === OWN_URL
        ? Promise.resolve({
            userid: OWN,
            enable: true,
            comment: "service account",
            email: "ops@example.com",
          })
        : Promise.reject(new Error(`unexpected GET ${path}`)),
    );
    await act(async () => {
      await qc.invalidateQueries();
    });
    await waitFor(() => {
      expect(document.getElementById("edit-email")).toHaveValue(
        "ops@example.com",
      );
    });
    expect(document.getElementById("edit-comment")).toHaveValue("retired");
    // Under the override, so by label rather than by role. The account is read
    // as enabled again by now, and the operator's untick still holds.
    expect(within(edit).getByLabelText("Account enabled")).not.toBeChecked();
    await user.click(overrideAction(confirm));

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    // No e-mail, though the form now shows one: Save Anyway confirms the edit
    // that was refused, field for field.
    const refusedEdit = { comment: "retired", enable: false };
    expect(mockedPut.mock.calls).toStrictEqual([
      [OWN_URL, refusedEdit],
      [`${OWN_URL}?force=true`, refusedEdit],
    ]);
  });

  it("re-sends the edit as it was refused, not the form as edited again while it was in flight", async () => {
    const first = deferred<unknown>();
    mockedPut.mockReturnValueOnce(first.promise);
    renderSection();

    const edit = await openEdit();
    await user.click(
      await within(edit).findByRole("checkbox", { name: "Account enabled" }),
    );
    await user.click(within(edit).getByRole("button", { name: "Save" }));
    // Save is held while the request is out, but the fields are not: before
    // the refusal comes back the operator ticks the account enabled again and
    // adds an e-mail.
    expect(
      await within(edit).findByRole("button", { name: "Saving..." }),
    ).toBeDisabled();
    const enabled = within(edit).getByRole("checkbox", {
      name: "Account enabled",
    });
    await user.click(enabled);
    const email = within(edit).getByRole("textbox", { name: "Email" });
    fill(email, "ops@example.com");
    expect(enabled).toBeChecked();
    expect(email).toHaveValue("ops@example.com");
    first.reject(refused());
    await user.click(overrideAction(await typedOverride(EDIT_TITLE)));

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    // The override describes the disable that was refused, so that is what it
    // forces, not the form as it stands now.
    expect(mockedPut.mock.calls).toStrictEqual([
      [OWN_URL, DISABLE],
      [`${OWN_URL}?force=true`, DISABLE],
    ]);
  });

  // Neither the override nor the form under it goes, and nothing else is sent:
  // closing would not recall the forced edit. The override's confirm button is
  // the last thing focused in it when the request disables it, and the focus
  // trap pulls focus back by refocusing the last element that had it, which does
  // nothing to a disabled button; focus that gets out stays out, and where it
  // goes next can be the form's own Cancel or Close, whose Enter would close the
  // form and unmount the held override.
  it("holds the override against every way out while the forced edit is in flight, and keeps focus inside it", async () => {
    const forced = deferred<unknown>();
    mockedPut
      .mockRejectedValueOnce(refused())
      .mockReturnValueOnce(forced.promise);
    renderSection();

    const form = await saveDisabled();
    const confirm = await typedOverride(EDIT_TITLE);
    await user.click(
      within(confirm).getByRole("button", { name: "Save anyway" }),
    );
    // The button says so once the request is out, which is when the dialog
    // holds; a dismissal before then would close it whatever the guard does.
    expect(
      await within(confirm).findByRole("button", { name: "Working..." }),
    ).toBeDisabled();
    expect(
      within(confirm).getByRole("button", { name: "Cancel" }),
    ).toBeDisabled();

    // Focus first, while it is where the request left it: a dismissal that
    // focuses something in the override gives the trap a place to pull focus
    // back to, which would hide that it had none.
    for (const [name, escape] of ESCAPES) {
      await user.click(backdropOf(confirm));
      expect(
        confirm,
        `a click outside it took the override away (before ${name})`,
      ).toBeInTheDocument();
      await escape(form);
      expect
        .soft(
          confirm.contains(document.activeElement),
          `focus is outside the override after ${name}`,
        )
        .toBe(true);
      expect(form).toBeInTheDocument();
    }
    for (const [name, dismiss] of DISMISSALS) {
      await dismiss(confirm);
      expect(confirm, `${name} took the override away`).toBeInTheDocument();
      expect(confirm).toHaveAttribute("data-state", "open");
      expect(form).toBeInTheDocument();
    }
    expect(mockedPut).toHaveBeenCalledTimes(2);

    // The edit settles on the override it was sent from.
    forced.resolve({ status: "ok" });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(mockedDelete).not.toHaveBeenCalled();
  });

  it("goes back to the form as it was on each way out of its override", async () => {
    // Every Save is refused until the last, an ordinary edit.
    for (let refusals = 0; refusals < 4; refusals += 1) {
      mockedPut.mockRejectedValueOnce(refused());
    }
    renderSection();

    const edit = await saveDisabled();
    const enabled = () =>
      within(edit).getByRole("checkbox", { name: "Account enabled" });
    const ways: [string, (dialog: HTMLElement) => Promise<void>][] = [
      [
        "Cancel",
        async (dialog) => {
          await user.click(
            within(dialog).getByRole("button", { name: "Cancel" }),
          );
        },
      ],
      ...DISMISSALS,
    ];
    for (const [index, [name, dismiss]] of ways.entries()) {
      await dismiss(await typedOverride(EDIT_TITLE));

      await waitFor(() => {
        expectNoOverride(`${name} left the override up`);
      });
      expect(
        screen.getByRole("dialog", { name: `Edit ${OWN}` }),
        `the form was replaced after ${name}`,
      ).toBe(edit);
      expect(enabled(), `the untick was lost after ${name}`).not.toBeChecked();
      expect(mockedPut).toHaveBeenCalledTimes(index + 1);
      // Save again: the same refusal, the same override.
      if (index < ways.length - 1) {
        await user.click(within(edit).getByRole("button", { name: "Save" }));
      }
    }

    // The form still saves, as an ordinary edit (ticked back, enable is no change).
    await user.click(enabled());
    fill(within(edit).getByRole("textbox", { name: "Comment" }), "kept");
    await user.click(within(edit).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(mockedPut.mock.calls).toEqual([
      ...Array.from({ length: 4 }, () => [OWN_URL, DISABLE]),
      [OWN_URL, { comment: "kept" }],
    ]);
    expect(mockedDelete).not.toHaveBeenCalled();
  });

  // On the app's own client too: neither failure of the forced edit, nor the
  // refusal before it, may raise a toast beside the form that shows it.
  it.each([
    ["a gateway failure", unreachable()],
    ["a second refusal", refused()],
  ])(
    "reports %s of the forced edit in the form, not in an override or a toast",
    async (_, failure) => {
      mockedPut.mockRejectedValueOnce(refused()).mockRejectedValueOnce(failure);
      renderSectionOnAppClient();

      await saveDisabled();
      const confirm = await typedOverride(EDIT_TITLE);
      await user.click(
        within(confirm).getByRole("button", { name: "Save anyway" }),
      );

      await waitFor(expectNoOverride);
      const edit = screen.getByRole("dialog", { name: `Edit ${OWN}` });
      expect(within(edit).getByText(failure.message)).toBeInTheDocument();
      expect(mockedToastError).not.toHaveBeenCalled();
      expect(mockedPut).toHaveBeenCalledTimes(2);
      expect(mockedDelete).not.toHaveBeenCalled();
    },
  );
});

// The app's QueryClient toasts, through the MutationCache in
// lib/query-client.ts, every failed mutation whose HOOK has no onError of its
// own; the onError a component gives mutate() does not count. While the edit
// dialog is open it shows the failure itself, the override for a refusal and
// the form for anything else, so useUpdateAccessUser opts out
// (errorsHandledLocally), and once the dialog is gone EditUserDialog toasts it
// (below). These run on the app's own kind of client, from the control its docs
// ask for (test/app-query-client.ts).
describe("an edit's failure is reported once, not also as a toast", () => {
  const PROBE = "PROBE-NOT-A-REAL-FAILURE";

  it("control: a failed mutation with no onError of its own toasts on this client", async () => {
    // On the client the tests below get, rendered as they are, so a change to
    // that client shows up here.
    const qc = renderSectionOnAppClient();
    // What each hook in access-queries.ts is before it opts out: a mutationFn
    // and no onError.
    const { result } = renderHook(
      () => useMutation({ mutationFn: () => Promise.reject(new Error(PROBE)) }),
      {
        wrapper: ({ children }: { children: ReactNode }) => (
          <QueryClientProvider client={qc}>{children}</QueryClientProvider>
        ),
      },
    );

    await act(async () => {
      await result.current.mutateAsync().catch(() => undefined);
    });

    expect(mockedToastError).toHaveBeenCalledTimes(1);
    expect(mockedToastError).toHaveBeenCalledWith(PROBE);
  });

  // One failure after another, from the same open form: each replaces the one
  // before it, and none opens an override or raises a toast beside the form.
  it("shows a 403, a 502 and a failure that is not the server's in the form, with no override and no toast", async () => {
    const failures: [failure: Error, shown: string][] = [
      [denied(), DENIED],
      [unreachable(), UNREACHABLE],
      // Not the server's answer, so the form words it itself, where the net
      // would have toasted the error's own text.
      [new Error("socket hang up"), "Failed to update user"],
    ];
    for (const [failure] of failures) mockedPut.mockRejectedValueOnce(failure);
    renderSectionOnAppClient();

    const edit = await saveDisabled();
    for (const [index, [, shown]] of failures.entries()) {
      expect(await within(edit).findByText(shown)).toBeInTheDocument();
      expectNoOverride();
      expect(mockedToastError).not.toHaveBeenCalled();
      expect(mockedPut).toHaveBeenCalledTimes(index + 1);
      if (index < failures.length - 1) {
        await user.click(within(edit).getByRole("button", { name: "Save" }));
      }
    }
    expect(mockedDelete).not.toHaveBeenCalled();
  });
});

// Only Save is held while a save is out, so the dialog can be dismissed under
// it, and the whole page can be left, by navigating or logging out. TanStack
// runs the callbacks given to mutate() only while the component is mounted, and
// the hook has opted out of the global toast, so a save that fails after that
// would be reported nowhere: EditUserDialog toasts it instead, naming the
// account, and one that succeeds must not close the dialog opened in the
// meantime.
describe("a save that settles after its edit dialog is gone", () => {
  // Every way the dialog goes while the save is out, one after another on one
  // page: each failure is toasted once, not also by the global net and not
  // again later, and a refusal, which the dialog would have answered with an
  // override, is worded as a refusal that was not acted on.
  it("toasts a failure that comes after the dialog was dismissed, by each of its ways out, once, and a refusal as a refusal", async () => {
    renderSectionOnAppClient();
    const ways: [string, (dialog: HTMLElement) => Promise<void>][] = [
      [
        "Cancel",
        async (dialog) => {
          await user.click(
            within(dialog).getByRole("button", { name: "Cancel" }),
          );
        },
      ],
      ...DISMISSALS,
    ];

    for (const [index, [name, leave]] of ways.entries()) {
      const request = holdNextPut();
      const edit = await saveDisabled();
      expect(
        await within(edit).findByRole("button", { name: "Saving..." }),
      ).toBeDisabled();
      await leave(edit);
      await waitFor(() => {
        expect(edit, `${name} left the dialog up`).not.toBeInTheDocument();
      });

      request.reject(denied());
      await waitFor(() => {
        expect(mockedToastError).toHaveBeenCalledTimes(index + 1);
      });
      await flushInAct();
      expect(mockedToastError).toHaveBeenCalledTimes(index + 1);
      expect(mockedToastError).toHaveBeenLastCalledWith(savingFailed(DENIED));
    }

    const request = holdNextPut();
    const edit = await saveDisabled();
    await within(edit).findByRole("button", { name: "Saving..." });
    await user.keyboard("{Escape}");
    await waitFor(() => {
      expect(edit).not.toBeInTheDocument();
    });
    request.reject(refused());
    await waitFor(() => {
      expect(mockedToastError).toHaveBeenCalledWith(SAVING_REFUSED);
    });
    await flushInAct();

    expect(mockedToastError).toHaveBeenCalledTimes(ways.length + 1);
    expectNoOverride();
    expect(screen.queryByRole("dialog")).toBeNull();
    // Nothing forced any of them: there was no one to ask.
    expect(mockedPut.mock.calls).toEqual(
      Array.from({ length: ways.length + 1 }, () => [OWN_URL, DISABLE]),
    );
  });

  it("toasts a failure that comes after the page was left, once", async () => {
    const request = holdNextPut();
    renderSectionOnAppClient();

    const edit = await saveDisabled();
    expect(
      await within(edit).findByRole("button", { name: "Saving..." }),
    ).toBeDisabled();
    cleanup();
    await waitFor(() => {
      expect(edit).not.toBeInTheDocument();
    });

    request.reject(denied());
    await waitFor(() => {
      expect(mockedToastError).toHaveBeenCalledWith(savingFailed(DENIED));
    });
    await flushInAct();
    expect(mockedToastError).toHaveBeenCalledTimes(1);
    expect(mockedPut).toHaveBeenCalledTimes(1);
  });

  // The live dialog treats a 409 as a refusal to override only for an edit that
  // was not forced: a forced one is past it, and its failure is the form's, in
  // the server's words. A toast for it follows the same rule.
  it.each([
    ["a 409", refused(), savingFailed(REFUSAL)],
    ["a gateway failure", unreachable(), savingFailed(UNREACHABLE)],
  ])(
    "toasts %s to a forced edit whose page was left, as the failure it is",
    async (_, failure, toasted) => {
      const forced = deferred<unknown>();
      mockedPut
        .mockRejectedValueOnce(refused())
        .mockReturnValueOnce(forced.promise);
      renderSectionOnAppClient();

      await saveDisabled();
      const confirm = await typedOverride(EDIT_TITLE);
      await user.click(
        within(confirm).getByRole("button", { name: "Save anyway" }),
      );
      // Nothing on the page can dismiss the override while the forced edit is
      // out, but leaving the page still takes it away.
      expect(
        await within(confirm).findByRole("button", { name: "Working..." }),
      ).toBeDisabled();
      cleanup();

      forced.reject(failure);
      await waitFor(() => {
        expect(mockedToastError).toHaveBeenCalledWith(toasted);
      });
      await flushInAct();

      // The refusal before it, which the override answered, raised none.
      expect(mockedToastError).toHaveBeenCalledTimes(1);
      expect(mockedPut).toHaveBeenCalledTimes(2);
    },
  );

  /**
   * Saves Nexara's own account with the request held (the caller queues it),
   * dismisses that dialog with Escape, and opens the Edit dialog of another
   * account in its place.
   */
  async function dismissForAnother() {
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === USERS_URL
          ? [
              { userid: OWN, enable: true, comment: "service account" },
              { userid: OTHER, enable: true },
            ]
          : [],
      ),
    );
    mockedGet.mockImplementation((path: string) => {
      if (path === OWN_URL) {
        return Promise.resolve({ userid: OWN, enable: true });
      }
      if (path === OTHER_URL) {
        return Promise.resolve({ userid: OTHER, enable: true });
      }
      return Promise.reject(new Error(`unexpected GET ${path}`));
    });
    const qc = renderSectionOnAppClient();

    const first = await saveDisabled();
    await within(first).findByRole("button", { name: "Saving..." });
    await user.keyboard("{Escape}");
    await waitFor(() => {
      expect(first).not.toBeInTheDocument();
    });
    await user.click(
      await screen.findByRole("button", { name: `Edit ${OTHER}` }),
    );
    const second = await screen.findByRole("dialog", { name: `Edit ${OTHER}` });
    await within(second).findByRole("textbox", { name: "Comment" });
    return { qc, second };
  }

  it("does not close the edit dialog opened in its place when it succeeds", async () => {
    const request = holdNextPut();
    const { qc, second } = await dismissForAnother();

    request.resolve({ status: "ok" });
    await waitFor(() => {
      expect(
        qc
          .getMutationCache()
          .getAll()
          .map((mutation) => mutation.state.status),
      ).toEqual(["success"]);
    });
    await flushInAct();

    expect(second).toBeInTheDocument();
    expect(second).toHaveAttribute("data-state", "open");
    expect(mockedToastError).not.toHaveBeenCalled();
    expect(mockedPut).toHaveBeenCalledTimes(1);
  });

  it("names the account in the toast when it fails over another account's open dialog, and leaves that dialog alone", async () => {
    const request = holdNextPut();
    const { second } = await dismissForAnother();

    request.reject(denied());
    await waitFor(() => {
      expect(mockedToastError).toHaveBeenCalledWith(savingFailed(DENIED));
    });
    await flushInAct();

    expect(mockedToastError).toHaveBeenCalledTimes(1);
    // The dialog that is open is the other account's, and this was not its save.
    expect(second).toBeInTheDocument();
    expect(second).toHaveAttribute("data-state", "open");
    expect(within(second).queryByText(DENIED)).toBeNull();
    expectNoOverride();
    expect(mockedPut).toHaveBeenCalledTimes(1);
  });
});

// A save outlives the dialog, and the session around it can end too: the
// protected outlet is keyed by user, so a sign-out, an expiry or someone else
// signing in takes the page away. A toast for what that user was doing would
// then carry their account names into the next user's Toaster, so a save sent
// in a session that has since ended reports nowhere
// (hooks/useSaveOutcome.ts). The same-session cases above are the controls.
describe("a save that settles after its session ended", () => {
  beforeEach(() => {
    signIn();
  });

  afterEach(() => {
    signOutForGood();
  });

  const GONE: [name: string, leave: () => Promise<void>][] = [
    [
      "the page was left",
      () => {
        cleanup();
        return Promise.resolve();
      },
    ],
    [
      "the dialog was dismissed",
      async () => {
        await user.keyboard("{Escape}");
      },
    ],
  ];

  it.each(GONE)(
    "control: toasts the failure once, in the same session, when %s",
    async (_, leave) => {
      const request = holdNextPut();
      renderSectionOnAppClient();

      const edit = await saveDisabled();
      await within(edit).findByRole("button", { name: "Saving..." });
      await leave();
      request.reject(denied());
      await waitFor(() => {
        expect(mockedToastError).toHaveBeenCalledWith(savingFailed(DENIED));
      });
      await flushInAct();

      expect(mockedToastError).toHaveBeenCalledTimes(1);
    },
  );

  const AFTER = GONE.flatMap(([gone, leave]) =>
    SESSION_ENDINGS.map(
      ([ending, end]) =>
        [`${ending}, when ${gone}`, leave, end] as [
          name: string,
          leave: () => Promise<void>,
          end: () => void,
        ],
    ),
  );

  it.each(AFTER)(
    "toasts nothing for a failure that comes after %s",
    async (_, leave, end) => {
      const request = holdNextPut();
      renderSectionOnAppClient();

      const edit = await saveDisabled();
      await within(edit).findByRole("button", { name: "Saving..." });
      await leave();
      end();
      request.reject(denied());
      await flushInAct();
      await flushInAct();

      expect(mockedToastError).not.toHaveBeenCalled();
      expect(mockedPut).toHaveBeenCalledTimes(1);
    },
  );

  it.each(SESSION_ENDINGS)(
    "shows nothing in the form for a failure that comes after %s, with the dialog still there",
    async (_, end) => {
      const request = holdNextPut();
      renderSectionOnAppClient();

      const edit = await saveDisabled();
      await within(edit).findByRole("button", { name: "Saving..." });
      end();
      request.reject(denied());
      await flushInAct();
      await flushInAct();

      expect(within(edit).queryByText(DENIED)).toBeNull();
      expect(mockedToastError).not.toHaveBeenCalled();
    },
  );
});

describe("an edit sends only what the operator touched", () => {
  it("holds Save and sends nothing until a field is touched, then sends an e-mail changed alone as that field alone", async () => {
    renderSection();

    const edit = await openEdit();
    const save = await within(edit).findByRole("button", { name: "Save" });
    expect(save).toBeDisabled();
    await user.click(save);
    expect(mockedPut).not.toHaveBeenCalled();

    // A submit that does not go through the disabled Save button, as
    // form.requestSubmit() does not. The mutation calls the transport a few
    // microtasks after it is asked to, so let them run before looking.
    const form = edit.querySelector("form");
    if (form === null) throw new Error("the edit dialog has no form");
    fireEvent.submit(form);
    await act(async () => {
      await Promise.resolve();
    });
    expect(mockedPut).not.toHaveBeenCalled();

    // The same submit does reach the handler: with a field touched it sends,
    // and the form showed the comment and an enabled account throughout, and
    // neither was touched, so neither goes out.
    const email = within(edit).getByRole("textbox", { name: "Email" });
    fill(email, "ops@example.com");
    expect(email).toHaveValue("ops@example.com");
    expect(save).toBeEnabled();
    fireEvent.submit(form);

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(mockedPut.mock.calls).toStrictEqual([
      [OWN_URL, { email: "ops@example.com" }],
    ]);
  });

  // Save is held by its pending flag only once that has rendered, a macrotask
  // after the submit: a second submit in between sent the edit twice.
  it("sends an edit once though it is submitted again before Save is held", async () => {
    renderSection();
    const edit = await openEdit();
    fill(within(edit).getByRole("textbox", { name: "Email" }), "a@example.com");
    const request = holdNextPut();
    const form = edit.querySelector("form");
    if (form === null) throw new Error("the edit dialog has no form");

    fireEvent.submit(form);
    fireEvent.submit(form);
    await act(async () => {
      await Promise.resolve();
    });
    request.resolve({});

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(mockedPut).toHaveBeenCalledTimes(1);
  });

  it("leaves enable out when only the comment of a disabled account is edited", async () => {
    mockedGet.mockImplementation((path: string) =>
      path === OWN_URL
        ? Promise.resolve({
            userid: OWN,
            enable: false,
            comment: "service account",
          })
        : Promise.reject(new Error(`unexpected GET ${path}`)),
    );
    renderSection();

    const edit = await openEdit();
    expect(
      await within(edit).findByRole("checkbox", { name: "Account enabled" }),
    ).not.toBeChecked();
    const comment = within(edit).getByRole("textbox", { name: "Comment" });
    fill(comment, "retired");
    expect(comment).toHaveValue("retired");
    await user.click(within(edit).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(mockedPut.mock.calls).toStrictEqual([
      [OWN_URL, { comment: "retired" }],
    ]);
  });
});

describe("an edit whose read of the account fails or stalls", () => {
  // Nothing to save from: no fields, and no Save to send an account of empty
  // fields with "Account enabled" ticked.
  function expectNoForm(edit: HTMLElement) {
    expect(within(edit).queryByRole("textbox")).toBeNull();
    expect(within(edit).queryByRole("checkbox")).toBeNull();
    expect(within(edit).queryByRole("button", { name: "Save" })).toBeNull();
  }

  it("shows the server's message in place of the form, and reads the account again on Retry", async () => {
    mockedGet.mockRejectedValueOnce(unreachable());
    renderSection();

    const edit = await openEdit();

    expect(await within(edit).findByText(UNREACHABLE)).toBeInTheDocument();
    expectNoForm(edit);
    await user.click(
      await within(edit).findByRole("button", { name: "Retry" }),
    );

    expect(
      await within(edit).findByRole("textbox", { name: "Comment" }),
    ).toHaveValue("service account");
    expect(within(edit).queryByText(UNREACHABLE)).toBeNull();
    expect(mockedGet).toHaveBeenCalledTimes(2);
  });

  it("says it could not load the account, in place of the form, when the failure is not the server's", async () => {
    mockedGet.mockRejectedValueOnce(new Error("socket hang up"));
    renderSection();

    const edit = await openEdit();

    expect(
      await within(edit).findByText("Could not load this account."),
    ).toBeInTheDocument();
    expectNoForm(edit);
  });

  it("keeps the form, with a notice, when a later read of an account it already has fails", async () => {
    const qc = renderSection();

    const edit = await openEdit();
    await within(edit).findByRole("textbox", { name: "Comment" });
    // Nothing to report while the reads are going well.
    expect(within(edit).queryByRole("status")).toBeNull();
    // An access change makes the account read again, and that read fails.
    // TanStack keeps the earlier data through it.
    mockedGet.mockRejectedValue(unreachable());
    await act(async () => {
      await qc.invalidateQueries();
    });
    expect(qc.getQueryState(OWN_KEY)?.status).toBe("error");
    expect(qc.getQueryState(OWN_KEY)?.data).toBeDefined();

    // The form is looked up again, not held from before the failed read: it
    // has to still be there, saying why what it shows may be out of date, and
    // to still save what is touched and nothing else.
    const notice = await within(edit).findByRole("status");
    expect(notice).toHaveTextContent(UNREACHABLE);
    expect(notice).toHaveTextContent("as last read");
    fill(
      within(edit).getByRole("textbox", { name: "Email" }),
      "ops@example.com",
    );
    await user.click(within(edit).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(mockedPut.mock.calls).toStrictEqual([
      [OWN_URL, { email: "ops@example.com" }],
    ]);
  });

  it("draws no form while the read is paused, and the form once it resumes", async () => {
    const qc = renderSection();
    await screen.findByRole("button", { name: `Edit ${OWN}` });

    // Offline, the read is neither loading nor failed and has no data, and it
    // stays so until the connection returns.
    act(() => {
      onlineManager.setOnline(false);
    });
    try {
      const edit = await openEdit();
      await waitFor(() => {
        expect(qc.getQueryState(OWN_KEY)?.fetchStatus).toBe("paused");
      });
      expectNoForm(edit);
      // Said, not a skeleton that never resolves.
      expect(edit).toHaveTextContent("Loading this account is paused.");
      expect(mockedGet).not.toHaveBeenCalled();

      act(() => {
        onlineManager.setOnline(true);
      });
      expect(
        await within(edit).findByRole("textbox", { name: "Comment" }),
      ).toHaveValue("service account");
    } finally {
      // Whatever happened above, no later test starts offline.
      act(() => {
        onlineManager.setOnline(true);
      });
    }
  });
});

describe("a delete refused as Nexara's own credential", () => {
  it("keeps its own override, which forces the delete", async () => {
    mockedDelete.mockRejectedValueOnce(refused());
    renderSection();

    await user.click(
      await screen.findByRole("button", { name: `Delete ${OWN}` }),
    );
    const ask = await screen.findByRole("alertdialog", {
      name: `Delete ${OWN}?`,
    });
    await user.click(within(ask).getByRole("button", { name: "Delete user" }));
    const confirm = await typedOverride(DELETE_TITLE);
    expect(
      within(confirm).queryByRole("button", { name: "Save anyway" }),
    ).toBeNull();
    await user.click(
      within(confirm).getByRole("button", { name: "Delete user" }),
    );

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(mockedDelete.mock.calls).toEqual([
      [OWN_URL],
      [`${OWN_URL}?force=true`],
    ]);
    expect(mockedPut).not.toHaveBeenCalled();
  });
});

// The three confirmations that hold while their request is out, each with the
// request it sends, the transport that must stay silent, and the override a
// refusal of it opens. A token's row buttons are named for its own id; its
// dialogs and override for the full one.
const SECRET = "00000000-0000-0000-0000-000000000000";
const HELD = [
  {
    name: "user delete",
    needsTokens: false,
    trigger: `Delete ${OWN}`,
    ask: `Delete ${OWN}?`,
    send: "Delete user",
    sending: "Deleting...",
    request: mockedDelete,
    other: mockedPut,
    title: DELETE_TITLE,
    typed: OWN,
    confirm: "Delete user",
    forced: undefined,
    sent: [[OWN_URL], [`${OWN_URL}?force=true`]],
  },
  {
    name: "token revoke",
    needsTokens: true,
    trigger: `Revoke ${TOKEN}`,
    ask: `Revoke ${FULL_TOKEN}?`,
    send: "Revoke token",
    sending: "Revoking...",
    request: mockedDelete,
    other: mockedPut,
    title: REVOKE_TITLE,
    typed: FULL_TOKEN,
    confirm: "Revoke token",
    forced: undefined,
    sent: [[TOKEN_URL], [`${TOKEN_URL}?force=true`]],
  },
  {
    name: "token regenerate",
    needsTokens: true,
    trigger: `Regenerate ${TOKEN}`,
    ask: `Regenerate ${FULL_TOKEN}?`,
    send: "Regenerate",
    sending: "Regenerating...",
    request: mockedPut,
    other: mockedDelete,
    title: REGENERATE_TITLE,
    typed: FULL_TOKEN,
    confirm: "Regenerate token",
    forced: { "full-tokenid": FULL_TOKEN, value: SECRET },
    sent: [
      [TOKEN_URL, { regenerate: true }],
      [`${TOKEN_URL}?force=true`, { regenerate: true }],
    ],
  },
];
type Held = (typeof HELD)[number];

/** Expands Nexara's own account, when the confirmation is on one of its tokens. */
async function expandFor(held: Held) {
  if (held.needsTokens) await user.click(await screen.findByText(OWN));
}

/** Opens the confirmation from the button in the table that asks for it. */
async function openHeld(held: Held): Promise<HTMLElement> {
  await user.click(await screen.findByRole("button", { name: held.trigger }));
  return screen.findByRole("alertdialog", { name: held.ask });
}

/**
 * Confirms an open confirmation, and waits for its button to say the request
 * is out. The hold starts there and not at the click: TanStack hands React
 * isPending a macrotask after mutate(), so a dismissal in between would close
 * the dialog whatever the guard does. No one presses a key that fast.
 */
async function sendHeld(held: Held, dialog: HTMLElement) {
  await user.click(within(dialog).getByRole("button", { name: held.send }));
  expect(
    await within(dialog).findByRole("button", { name: held.sending }),
  ).toBeDisabled();
}

describe("a confirmation held while its request is in flight", () => {
  it.each(HELD)(
    "holds the $name dialog, then the override its refusal opens, until their requests settle",
    async (held) => {
      const { request, other, title, typed, confirm, forced, sent } = held;
      const first = deferred<unknown>();
      const second = deferred<unknown>();
      request
        .mockReturnValueOnce(first.promise)
        .mockReturnValueOnce(second.promise);
      renderSection();
      await expandFor(held);

      // With nothing in flight Cancel and Escape both close it: what the guard
      // must let through before the request is out, and stop after.
      const byCancel = await openHeld(held);
      await user.click(
        within(byCancel).getByRole("button", { name: "Cancel" }),
      );
      await waitFor(() => {
        expect(byCancel).not.toBeInTheDocument();
      });
      const byEscape = await openHeld(held);
      await user.keyboard("{Escape}");
      await waitFor(() => {
        expect(byEscape).not.toBeInTheDocument();
      });
      expect(request).not.toHaveBeenCalled();

      const dialog = await openHeld(held);
      await sendHeld(held, dialog);
      expect(
        within(dialog).getByRole("button", { name: "Cancel" }),
      ).toBeDisabled();

      // Both buttons are disabled, so the dialog has nothing to tab between,
      // and focus left on the button that was pressed would walk out into the
      // page on Tab, to a row's Edit that Enter opens the edit dialog from.
      // Focus is on the dialog itself instead, and Tab leaves it there.
      await user.tab();
      expect(
        dialog.contains(document.activeElement),
        "Tab left the dialog",
      ).toBe(true);
      await user.tab({ shift: true });
      expect(
        dialog.contains(document.activeElement),
        "Shift+Tab left the dialog",
      ).toBe(true);

      await user.keyboard("{Escape}");
      expect(dialog).toBeInTheDocument();
      expect(dialog).toHaveAttribute("data-state", "open");
      expect(request).toHaveBeenCalledTimes(1);

      // The refusal lands on the dialog it answers, which gives way to the
      // override that names this action. By element and not by role: under the
      // override, an alert dialog still open would be hidden from a role query.
      first.reject(refused());
      const override = await typedOverride(title, typed);
      expect(within(override).getByText(REFUSAL)).toBeInTheDocument();
      expect(dialog).not.toBeInTheDocument();

      // Confirmed, it sends the request it names and no other: the other
      // transport, where the wrong override once sent its request, stays quiet.
      // The override then holds in its turn. Each override's call site wires its
      // own pending, the token one to either token request, so each is proved
      // on its own.
      await user.click(within(override).getByRole("button", { name: confirm }));
      expect(other).not.toHaveBeenCalled();
      expect(
        await within(override).findByRole("button", { name: "Working..." }),
      ).toBeDisabled();
      expect(
        within(override).getByRole("button", { name: "Cancel" }),
      ).toBeDisabled();
      await user.keyboard("{Escape}");
      expect(override).toBeInTheDocument();
      expect(override).toHaveAttribute("data-state", "open");
      expect(request).toHaveBeenCalledTimes(2);

      // A regenerated token's secret opens over the override as it goes, so this
      // looks at the element rather than at what a role query can see past it.
      second.resolve(forced);
      await waitFor(() => {
        expect(override).not.toBeInTheDocument();
      });
      expect(request.mock.calls).toEqual(sent);
      expect(other).not.toHaveBeenCalled();
    },
  );

  // The override opens as the alert dialog that led to it closes, and cancelling
  // it sends focus back through that dialog to what opened it: the row's button.
  // The dialog it passes through is the one focus was moved to, not a button.
  it.each(HELD)(
    "sends focus back to the $name button when the override its refusal opens is cancelled",
    async (held) => {
      const pending = deferred<unknown>();
      held.request.mockReturnValueOnce(pending.promise);
      renderSection();
      await expandFor(held);
      const trigger = await screen.findByRole("button", { name: held.trigger });
      const dialog = await openHeld(held);
      await sendHeld(held, dialog);

      pending.reject(refused());
      const override = await screen.findByRole("dialog", { name: held.title });
      await user.click(
        within(override).getByRole("button", { name: "Cancel" }),
      );

      await waitFor(() => {
        expect(trigger).toHaveFocus();
      });
      expect(held.other).not.toHaveBeenCalled();
    },
  );

  // A hold that outlived its request would leave the dialog up with nothing
  // that could close it, so it has to let go on every outcome.
  it.each(HELD)(
    "lets go of the $name dialog when its request succeeds",
    async (held) => {
      const pending = deferred<unknown>();
      held.request.mockReturnValueOnce(pending.promise);
      renderSection();
      await expandFor(held);
      const dialog = await openHeld(held);
      await sendHeld(held, dialog);

      pending.resolve(held.forced);

      await waitFor(() => {
        expect(dialog).not.toBeInTheDocument();
      });
      expectNoOverride();
      expect(held.request).toHaveBeenCalledTimes(1);
      expect(held.other).not.toHaveBeenCalled();
    },
  );

  it.each(HELD)(
    "lets go of the $name dialog when its request fails, and reports it without an override",
    async (held) => {
      const pending = deferred<unknown>();
      held.request.mockReturnValueOnce(pending.promise);
      renderSection();
      await expandFor(held);
      const dialog = await openHeld(held);
      await sendHeld(held, dialog);

      pending.reject(unreachable());

      await waitFor(() => {
        expect(dialog).not.toBeInTheDocument();
      });
      expect(await screen.findByText(UNREACHABLE)).toBeInTheDocument();
      expectNoOverride();
      expect(held.request).toHaveBeenCalledTimes(1);
      expect(held.other).not.toHaveBeenCalled();
    },
  );
});

describe("the Delete button", () => {
  it("is not offered for root@pam, which Proxmox's own console does not delete either, and is for another account", async () => {
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === USERS_URL
          ? [
              { userid: "root@pam", enable: true },
              { userid: OTHER, enable: true },
            ]
          : [],
      ),
    );
    renderSection();

    expect(
      await screen.findByRole("button", { name: `Delete ${OTHER}` }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Edit root@pam" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Delete root@pam" }),
    ).not.toBeInTheDocument();
  });
});

// Proxmox's own user dialogs (UserEdit.js) and list (UserView.js): an edit sends
// groups as the whole membership, the password is the pve realm's alone, and an
// account whose expiry has passed is not shown as enabled.
describe("Proxmox's user dialogs and list", () => {
  it("adds a group by sending the whole membership and nothing else", async () => {
    mockedGet.mockResolvedValue({
      userid: OWN,
      enable: true,
      groups: ["group01"],
    });
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === USERS_URL
          ? [{ userid: OWN, enable: true }]
          : path === `/api/v1/clusters/${CLUSTER}/access/groups`
            ? [{ groupid: "group01" }, { groupid: "group02" }]
            : [],
      ),
    );
    renderSection();

    const edit = await openEdit();
    await user.click(
      await within(edit).findByRole("checkbox", { name: "group02" }),
    );
    await user.click(within(edit).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(mockedPut.mock.calls).toStrictEqual([
        [OWN_URL, { groups: "group01,group02" }],
      ]);
    });
  });

  it("offers no password for a pam account, and creates it without one", async () => {
    const mockedPost = vi.mocked(apiClient.post).mockResolvedValue({});
    renderSection();

    await user.click(
      await screen.findByRole("button", { name: "Create user" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Create Proxmox user",
    });
    expect(within(dialog).getByLabelText("Realm")).toHaveValue("pam");
    expect(within(dialog).queryByLabelText("Password")).toBeNull();
    fill(within(dialog).getByLabelText("User name"), "alice");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() => {
      expect(mockedPost.mock.calls).toStrictEqual([
        [USERS_URL, { userid: "alice@pam" }],
      ]);
    });
    // The pve realm is the one whose passwords Proxmox keeps.
    await user.click(screen.getByRole("button", { name: "Create user" }));
    const again = await screen.findByRole("dialog", {
      name: "Create Proxmox user",
    });
    fill(within(again).getByLabelText("Realm"), "pve");
    expect(within(again).getByLabelText("Password")).toBeInTheDocument();
  });

  it("shows an account's realm, name and TFA, and one past its expiry as Expired", async () => {
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === USERS_URL
          ? [
              {
                userid: OTHER,
                enable: true,
                expire: 1_700_000_000,
                firstname: "Alice",
                lastname: "Example",
                has_keys: true,
                "totp-locked": true,
              },
            ]
          : [],
      ),
    );
    renderSection();

    const row = (await screen.findByText(OTHER)).closest("tr");
    if (!row) throw new Error("the account has no row");
    for (const cell of ["pve", "Expired", "Alice Example", "TOTP locked"]) {
      expect(within(row).getByText(cell)).toBeInTheDocument();
    }
    expect(within(row).queryByText("Enabled")).toBeNull();
  });
});

// Proxmox's token dialog (TokenEdit.js): an Edit sends what was changed and
// nothing else, and shows no secret unless the answer carries one. Regenerate
// needs pve-manager 9.1.10 on every node (lib/tokens.test.ts has the rule).
describe("an API token's Edit and Regenerate", () => {
  it("sends only a changed comment, and shows no secret for an answer without one", async () => {
    renderSection();
    await user.click(await screen.findByText(OWN));

    await user.click(
      await screen.findByRole("button", { name: `Edit ${TOKEN}` }),
    );
    const edit = await screen.findByRole("dialog", {
      name: `Edit ${FULL_TOKEN}`,
    });
    fill(within(edit).getByRole("textbox", { name: "Comment" }), "edited");
    await user.click(within(edit).getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(edit).not.toBeInTheDocument();
    });
    expect(mockedPut.mock.calls).toStrictEqual([
      [TOKEN_URL, { comment: "edited" }],
    ]);
    expect(
      screen.queryByRole("dialog", { name: "API token created" }),
    ).toBeNull();
  });

  it("is not offered to regenerate on a node older than 9.1.10, and says what to do", async () => {
    mockedList.mockImplementation((path: string) =>
      Promise.resolve(
        path === USERS_URL
          ? [{ userid: OWN, enable: true }]
          : path === TOKENS_URL
            ? [{ userid: OWN, tokenid: TOKEN, privsep: true }]
            : path === `/api/v1/clusters/${CLUSTER}/nodes`
              ? [{ name: "pve-01", pve_version: "pve-manager/9.1.9/0123" }]
              : [],
      ),
    );
    renderSection();
    await user.click(await screen.findByText(OWN));

    const regenerate = await screen.findByRole("button", {
      name: `Regenerate ${TOKEN}`,
    });
    await waitFor(() => {
      expect(regenerate).toBeDisabled();
    });
    expect(regenerate.parentElement).toHaveAttribute(
      "title",
      "Needs Proxmox VE 9.1.10 or later. Delete the token and create it again, then grant its permissions again.",
    );
  });
});

// The token dialog follows the datacenter token policy, read when it opens
// (lib/token-policy.test.ts has the rules): one Add under two of its keys.
describe("an API token's Create under a datacenter token policy", () => {
  it("locks privilege separation on and starts on the day the maximum lifetime ends", async () => {
    const now = Math.floor(Date.now() / 1000);
    mockedGet.mockImplementation((path: string) =>
      path === `/api/v1/clusters/${CLUSTER}/access/token-policy`
        ? Promise.resolve({
            token_policy: {
              "require-expiry": false,
              "max-lifetime": 172_800,
              "default-to-max-lifetime": false,
              "disallow-expiry-extension": false,
              "allow-extension-on-regenerate": false,
              "require-privilege-separation": true,
            },
            now,
          })
        : Promise.reject(new Error(`unexpected GET ${path}`)),
    );
    const mockedPost = vi
      .mocked(apiClient.post)
      .mockResolvedValue({ "full-tokenid": `${OWN}!token02`, value: "" });
    renderSection();
    await user.click(await screen.findByText(OWN));

    await user.click(
      await screen.findByRole("button", { name: "Create token" }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: `Create API token for ${OWN}`,
    });
    const privsep = await within(dialog).findByRole("checkbox", {
      name: "Privilege separation",
    });
    expect(privsep).toBeChecked();
    expect(privsep).toBeDisabled();
    fill(within(dialog).getByLabelText("Token ID"), "token02");
    await user.click(within(dialog).getByRole("button", { name: "Create" }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledTimes(1);
    });
    const body = mockedPost.mock.calls[0]?.[1] as {
      privsep: boolean;
      expire: number;
    };
    expect(body.privsep).toBe(true);
    // The day of now + the maximum, at its start.
    expect(body.expire).toBeGreaterThan(now + 172_800 - 86_400);
    expect(body.expire).toBeLessThanOrEqual(now + 172_800);
  });
});

// Proxmox's Permissions window (PermissionView.js), per user and per token:
// what the id may do, read live for it.
describe("an account's Permissions", () => {
  it("shows what the account may do, path by path", async () => {
    const PERMS_URL = `/api/v1/clusters/${CLUSTER}/access/permissions?userid=nexara%40pve`;
    mockedGet.mockImplementation((path: string) =>
      path === PERMS_URL
        ? Promise.resolve({ "/vms": { "VM.Audit": true } })
        : Promise.reject(new Error(`unexpected GET ${path}`)),
    );
    renderSection();

    await user.click(
      await screen.findByRole("button", { name: `Permissions of ${OWN}` }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: `${OWN} – granted permissions`,
    });
    expect(await within(dialog).findByText("VM.Audit")).toBeInTheDocument();
    expect(within(dialog).getByText("/vms")).toBeInTheDocument();
  });
});
