import {
  columnVisibilityFeature,
  createPaginatedRowModel,
  createSortedRowModel,
  rowPaginationFeature,
  rowSelectionFeature,
  rowSortingFeature,
  sortFn_alphanumeric,
  tableFeatures,
  type ColumnDef,
  type Row,
  type Table,
} from "@tanstack/react-table";
import type { InventoryRow } from "../types/inventory";

/**
 * What the inventory table does; TanStack Table ships nothing else. Rows are
 * filtered before they reach it. A column of names sets `sortFn`: left to pick
 * one, the table goes by the first ten rows and may put linux10 before linux2.
 */
export const inventoryFeatures = tableFeatures({
  columnVisibilityFeature,
  rowPaginationFeature,
  rowSelectionFeature,
  rowSortingFeature,
  paginatedRowModel: createPaginatedRowModel(),
  sortedRowModel: createSortedRowModel(),
  sortFns: { alphanumeric: sortFn_alphanumeric },
});

type InventoryFeatures = typeof inventoryFeatures;
export type InventoryColumnDef = ColumnDef<InventoryFeatures, InventoryRow>;
export type InventoryTable = Table<InventoryFeatures, InventoryRow>;
export type InventoryTableRow = Row<InventoryFeatures, InventoryRow>;
