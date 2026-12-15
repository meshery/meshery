const { chromium } = require('.pnpm/playwright@1.66.0/node_modules/playwright');

(async () => {
  const browser = await chromium.launch({ headless: true });
  const page = await browser.newPage();
  
  // Try the UI dev server first
  console.log('Trying UI dev server on port 3000...');
  try {
    await page.goto('http://localhost:3000/', { waitUntil: 'domcontentloaded', timeout: 15000 });
    console.log('Page title:', await page.title());
    
    // Check for aria-labels
    const editAria = await page.locator('[aria-label="Edit"]').first();
    const deleteAria = await page.locator('[aria-label="Delete"]').first();
    
    if (await editAria.count() > 0) {
      console.log('Found Edit aria-label:', await editAria.getAttribute('aria-label'));
    } else {
      console.log('No Edit aria-label found');
    }
    
    if (await deleteAria.count() > 0) {
      console.log('Found Delete aria-label:', await deleteAria.getAttribute('aria-label'));
    } else {
      console.log('No Delete aria-label found');
    }
    
    // Check for buttons with text 'Edit' and 'Delete'
    const editBtn = page.getByRole('button', { name: 'Edit' });
    const deleteBtn = page.getByRole('button', { name: 'Delete' });
    
    if (await editBtn.count() > 0) {
      console.log('Found Edit button by role');
    } else {
      console.log('No Edit button by role found');
    }
    
    if (await deleteBtn.count() > 0) {
      console.log('Found Delete button by role');
    } else {
      console.log('No Delete button by role found');
    }
  } catch (e) {
    console.log('Error loading UI dev server:', e.message);
  }
  
  await browser.close();
})();
