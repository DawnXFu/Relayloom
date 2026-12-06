import { createServer } from 'vite';

process.env.VITE_E2E_MOCK = '1';
const server = await createServer({
  server: { port: 5173, strictPort: true, open: process.argv.includes('--open') },
});
await server.listen();
server.printUrls();
