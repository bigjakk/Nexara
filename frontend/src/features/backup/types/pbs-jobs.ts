/**
 * A PBS job as GET …/verify-jobs/:job_id reads it live: the job under PBS's
 * own option names, and the digest of PBS's configuration file, which a
 * change or removal sends back so PBS refuses it if the file changed since.
 */
export interface PBSJobRead<T> {
  config: T;
  digest: string;
}

/** A verify job's options, PBS's VerificationJobConfig; unset ones are left out. */
export interface PBSVerifyJobConfig {
  id: string;
  store: string;
  ns?: string;
  "max-depth"?: number;
  /** PBS's default is true. */
  "ignore-verified"?: boolean;
  /** Days; unset is never. */
  "outdated-after"?: number;
  schedule?: string;
  comment?: string;
  "read-threads"?: number;
  "verify-threads"?: number;
}

/** What POST …/verify-jobs takes: the options, the new job's id as job_id. */
export type VerifyJobCreate = Omit<PBSVerifyJobConfig, "id"> & {
  job_id?: string;
};

/**
 * What PUT …/verify-jobs/:job_id takes: the options it sets, those it clears,
 * and the digest of the read it was made from.
 */
export type VerifyJobChange = Partial<Omit<PBSVerifyJobConfig, "id">> & {
  delete?: string[];
  digest?: string;
};

/** A prune job's options, PBS's PruneJobConfig; unset ones are left out. */
export interface PBSPruneJobConfig {
  id: string;
  store: string;
  schedule: string;
  /** PBS's own spelling: true is a job that runs only when run now. */
  disable?: boolean;
  ns?: string;
  "max-depth"?: number;
  comment?: string;
  "keep-last"?: number;
  "keep-hourly"?: number;
  "keep-daily"?: number;
  "keep-weekly"?: number;
  "keep-monthly"?: number;
  "keep-yearly"?: number;
}

/** What POST …/prune-jobs takes: the options, the new job's id as job_id. */
export type PruneJobCreate = Omit<PBSPruneJobConfig, "id"> & {
  job_id?: string;
};

/** What PUT …/prune-jobs/:job_id takes, as VerifyJobChange for a verify job. */
export type PruneJobChange = Partial<Omit<PBSPruneJobConfig, "id">> & {
  delete?: string[];
  digest?: string;
};
