import { useTranslation } from "react-i18next";

import { Panel } from "@/components/page/Panel";
import { useAuth } from "@/hooks/useAuth";

import {
  type AccessCapabilities,
  type AccessToken,
  useAccessUsers,
  useClusterTokenId,
} from "../api/access-queries";
import { TokenList } from "./TokenList";

/**
 * Every user's API tokens in one table, as Proxmox's API Tokens view lists
 * them (TokenView.js), from the users list's tokens (full=1): one read, with
 * the same actions as under a user.
 */
export function AccessTokensSection({
  clusterId,
  capabilities,
}: {
  clusterId: string;
  capabilities: AccessCapabilities;
}) {
  const { t } = useTranslation("access");
  const { canManage } = useAuth();
  const usersQuery = useAccessUsers(clusterId);
  const ownTokenId = useClusterTokenId(clusterId);
  const users = usersQuery.data ?? [];
  const tokens: AccessToken[] = users.flatMap((u) =>
    (u.tokens ?? []).map((token) => ({ ...token, userid: u.userid })),
  );

  return (
    <Panel
      flush
      title={t("tokens.title")}
      aside={
        tokens.length > 0
          ? t("tokens.allAside", { count: tokens.length })
          : undefined
      }
    >
      <div className="px-[18px] pb-1">
        <TokenList
          clusterId={clusterId}
          tokens={tokens}
          loading={usersQuery.isLoading}
          manageable={canManage("access") && capabilities.canModifyUsers}
          privileges={capabilities.privileges}
          ownTokenId={ownTokenId}
          owner={null}
          users={users.map((u) => u.userid)}
        />
      </div>
    </Panel>
  );
}
