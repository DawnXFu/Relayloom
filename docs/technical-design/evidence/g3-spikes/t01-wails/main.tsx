import React, { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Events } from '@wailsio/runtime';
import { Probe } from './bindings/relayloom-wails-spike';

const revision = '9007199254740993';

function Spike() {
  const [status, setStatus] = useState('Checking bridge');
  const [dialog, setDialog] = useState('');
  useEffect(() => {
    const event = new Promise<string>((resolve) => {
      const unsubscribe = Events.On('spike:echo', (message) => {
        unsubscribe();
        resolve(message.data.revision);
      });
    });
    async function check() {
      const result = await Probe.Echo({ revision });
      const value = await Promise.race([
        event,
        new Promise((_, reject) => setTimeout(() => reject(Error('event timeout')), 3000)),
      ]);
      const denied = await Probe.Echo({ revision: 'bad' }).then(() => false, () => true);
      if (result.revision !== revision || value !== revision || !denied) {
        throw Error('Bridge contract failed');
      }
      await Probe.Record('binding-event-error-pass');
      setStatus('Binding, event and error passed');
    }
    check().catch((error) => setStatus(String(error)));
  }, []);
  return <main>
    <h1>Relayloom G3 Spike</h1>
    <p>{status}</p>
    <button onClick={async () => setDialog(await Probe.Dialog() ? 'Selected' : 'Cancelled')}>Open file dialog</button>
    <p>{dialog}</p>
  </main>;
}

createRoot(document.getElementById('root')!).render(<Spike />);
