import { useTranslation } from "react-i18next";
import { Stat } from "@/components/page/StatStrip";
import { formatBytes } from "@/lib/format";
import { usePBSS3Statistics } from "../api/pbs-datastore-admin-queries";
import { readKeys } from "../lib/datastore-options";
import { PBS_FEATURES, pbsOffers, usePBSVersion } from "../lib/pbs-version";

/**
 * An S3 datastore's cells of the summary strip (www/datastore/Summary.js): its
 * endpoint and bucket, from the configuration's backend, and, from PBS 4.1.7,
 * the traffic and requests it has made since the counters were reset.
 */
export function DatastoreS3Stats({
  pbsId,
  store,
  backend,
}: {
  pbsId: string;
  store: string;
  /** The datastore's `backend` property string, once read. */
  backend: string | undefined;
}) {
  const { t } = useTranslation("backup");
  const version = usePBSVersion(pbsId);
  const statistics = usePBSS3Statistics(
    pbsId,
    store,
    pbsOffers(version, PBS_FEATURES.S3_STATISTICS),
  );
  const { client, bucket } = readKeys(backend, ["client", "bucket"]);
  const counters = statistics.data?.["s3-statistics"] ?? null;
  return (
    <>
      <Stat
        label={t("datastore.s3.endpoint")}
        value={client === "" ? "—" : client}
        sub={bucket === "" ? undefined : t("datastore.s3.bucket", { bucket })}
      />
      {counters !== null && (
        <>
          <Stat
            label={t("datastore.s3.traffic")}
            value={`↓ ${formatBytes(counters.downloaded)}`}
            sub={`↑ ${formatBytes(counters.uploaded)}`}
          />
          <Stat
            label={t("datastore.s3.requests")}
            value={String(
              counters.get +
                counters.post +
                counters.put +
                counters.head +
                counters.delete,
            )}
            sub={t("datastore.s3.requestKinds", {
              get: counters.get,
              put: counters.put,
              post: counters.post,
              head: counters.head,
              delete: counters.delete,
            })}
          />
        </>
      )}
    </>
  );
}
