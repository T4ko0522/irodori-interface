interface ImportMetaEnv {
  readonly PUBLIC_API_BASE_URL: string;
  readonly PUBLIC_WEB_ORIGIN: string;
}
interface ImportMeta {
  readonly env: ImportMetaEnv;
}
