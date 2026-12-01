// The two guides as the build parsed them (vite-plugin-docs.ts, lib/model.ts).
declare module "virtual:nexara-docs" {
  const data: import("./lib/model").DocsData;
  export default data;
}
