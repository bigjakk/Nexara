/** One point of GET /pbs-servers/:id/rrd; a value the RRD lacks is absent. */
export interface PBSNodeRRDEntry {
  time: number;
  cpu?: number;
  iowait?: number;
  memtotal?: number;
  memused?: number;
  swaptotal?: number;
  swapused?: number;
  netin?: number;
  netout?: number;
  loadavg?: number;
  total?: number;
  used?: number;
  read_ios?: number;
  read_bytes?: number;
  write_ios?: number;
  write_bytes?: number;
  io_ticks?: number;
}
