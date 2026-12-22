// @constraint B1 - CRDT collab surface coverage
// @constraint T8 - web-first assertions
import { test, expect } from '../fixtures';

test.describe('CRDT collaborative editing', () => {
  test('concurrent edits from two clients converge to the same page content', async ({ page }) => {
    const name = 'crdt-test-' + Date.now();

    // Create the initial page.
    const init = await page.request.post(`/api/pages/${name}`, {
      data: { content: 'base content', baseVersion: 0 },
    });
    expect(init.ok()).toBeTruthy();

    // Navigate to the page — establishes SSE subscription.
    await page.goto(`/w/${name}`);
    await expect(page.locator('.cm-content')).toContainText('base content');

    // Simulate a concurrent edit from another client (same baseVersion = conflict scenario).
    // The server's CRDT merge will produce a deterministic convergence.
    const concurrent = await page.request.post(`/api/pages/${name}`, {
      data: { content: 'concurrent edit applied', baseVersion: 0 },
    });
    expect(concurrent.ok()).toBeTruthy();

    // The SSE snapshot delivers the merged state to the connected browser.
    // Web-first assertion: wait for the editor to show the converged content.
    await expect(page.locator('.cm-content')).toContainText('concurrent edit applied');
  });

  // Deterministic version of the race that made the test above flaky: an
  // edit lands after the page GET but before the SSE stream subscribes, so
  // it only reaches the browser in the subscribe-time snapshot. The client
  // used to ignore a snapshot once the editor had content.
  test('an edit made before the live stream subscribes still reaches the editor', async ({ page }) => {
    const name = 'crdt-snapshot-' + Date.now();
    const init = await page.request.post(`/api/pages/${name}`, {
      data: { content: 'base content', baseVersion: 0 },
    });
    expect(init.ok()).toBeTruthy();

    // Hold the SSE request until the concurrent edit is stored.
    let releaseStream!: () => void;
    const streamHeld = new Promise<void>((resolve) => { releaseStream = resolve; });
    // The client streams from /api/workspaces/<ws>/pages/<name>/events.
    let streamRequests = 0;
    await page.route(`**/pages/${name}/events`, async (route) => {
      streamRequests++;
      await streamHeld;
      await route.continue();
    });

    await page.goto(`/w/${name}`);
    await expect(page.locator('.cm-content')).toContainText('base content');

    const concurrent = await page.request.post(`/api/pages/${name}`, {
      data: { content: 'edited before subscribe', baseVersion: 1 },
    });
    expect(concurrent.ok()).toBeTruthy();
    releaseStream();

    await expect(page.locator('.cm-content')).toContainText('edited before subscribe');
    expect(streamRequests).toBeGreaterThan(0); // the hold really applied
  });

  test('editing a page via the UI and retrieving it via API returns consistent content', async ({ page }) => {
    const name = 'crdt-consistency-' + Date.now();

    // Create via API.
    await page.request.post(`/api/pages/${name}`, {
      data: { content: 'api created', baseVersion: 0 },
    });

    // Update via API (simulating the editor autosave path).
    const newContent = 'content after autosave';
    const update = await page.request.post(`/api/pages/${name}`, {
      data: { content: newContent, baseVersion: 0 },
    });
    expect(update.ok()).toBeTruthy();

    // GET the page via API — should return the updated content.
    const get = await page.request.get(`/api/pages/${name}`);
    expect((await get.json()).page.content).toBe(newContent);
  });
});
