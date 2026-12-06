globalThis.__throwsCount = (globalThis.__throwsCount || 0) + 1;
throw new Error('boom ' + globalThis.__throwsCount);
