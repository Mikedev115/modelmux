// Subpath prefix baked in at build time by vite.config.ts (define __BASE_PATH__).
declare const __BASE_PATH__: string;

export const BASE_PATH: string = __BASE_PATH__;
