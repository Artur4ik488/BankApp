const state = {
  user: null,
  accounts: [],
  users: [],
  operation: null,
  accountID: null,
  deleteAccountID: null,
  authMode: "login",
  activity: [],
};

const MAX_MONEY_CENTS = 9_000_000_000_000_000;
const API_TIMEOUT_MS = 10_000;

const elements = {
  authScreen: document.querySelector("#auth-screen"),
  appShell: document.querySelector("#app-shell"),
  authForm: document.querySelector("#auth-form"),
  authUsername: document.querySelector("#auth-username"),
  authPassword: document.querySelector("#auth-password"),
  authSubmit: document.querySelector("#auth-submit"),
  authTitle: document.querySelector("#auth-title"),
  authDescription: document.querySelector("#auth-description"),
  authHint: document.querySelector("#auth-hint"),
  loginTab: document.querySelector("#login-tab"),
  registerTab: document.querySelector("#register-tab"),
  accountList: document.querySelector("#account-list"),
  accountCount: document.querySelector("#account-count"),
  totalBalance: document.querySelector("#total-balance"),
  largestBalance: document.querySelector("#largest-balance"),
  lastUpdated: document.querySelector("#last-updated"),
  serviceStatus: document.querySelector("#service-status"),
  statusDot: document.querySelector("#status-dot"),
  connectionLabel: document.querySelector("#connection-label"),
  sidebarUsername: document.querySelector("#sidebar-username"),
  sidebarRole: document.querySelector("#sidebar-role"),
  sidebarAvatar: document.querySelector("#sidebar-avatar"),
  balanceScope: document.querySelector("#balance-scope"),
  accountsEyebrow: document.querySelector("#accounts-eyebrow"),
  createDialog: document.querySelector("#create-account-dialog"),
  createForm: document.querySelector("#create-account-form"),
  createSubmit: document.querySelector("#create-account-submit"),
  ownerInput: document.querySelector("#account-owner"),
  moneyDialog: document.querySelector("#money-dialog"),
  moneyForm: document.querySelector("#money-form"),
  moneyTitle: document.querySelector("#money-title"),
  moneyEyebrow: document.querySelector("#money-eyebrow"),
  moneySubmit: document.querySelector("#money-submit"),
  moneyAmount: document.querySelector("#money-amount"),
  selectedAccount: document.querySelector("#selected-account"),
  deleteDialog: document.querySelector("#delete-account-dialog"),
  deleteForm: document.querySelector("#delete-account-form"),
  deleteSubmit: document.querySelector("#delete-account-submit"),
  deleteCopy: document.querySelector("#delete-account-copy"),
  transferForm: document.querySelector("#transfer-form"),
  transferFrom: document.querySelector("#transfer-from"),
  transferTo: document.querySelector("#transfer-to"),
  transferAmount: document.querySelector("#transfer-amount"),
  transferHint: document.querySelector("#transfer-hint"),
  activityList: document.querySelector("#activity-list"),
  adminUserList: document.querySelector("#admin-user-list"),
  adminUserCount: document.querySelector("#admin-user-count"),
  adminAccountCount: document.querySelector("#admin-account-count"),
  toastRegion: document.querySelector("#toast-region"),
};

const currency = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" });

function formatMoney(cents) {
  return currency.format(cents / 100);
}

function amountToCents(value) {
  const normalized = String(value).trim();
  if (!/^\d+(\.\d{1,2})?$/.test(normalized)) {
    throw new Error("Enter a valid amount with no more than two decimal places.");
  }
  const cents = Math.round((Number(normalized) + Number.EPSILON) * 100);
  if (!Number.isSafeInteger(cents) || cents <= 0 || cents > MAX_MONEY_CENTS) {
    throw new Error("Enter an amount greater than zero and within the supported limit.");
  }
  return cents;
}

function escapeHTML(value) {
  return String(value).replace(/[&<>'"]/g, (character) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", "'": "&#39;", '"': "&quot;",
  })[character]);
}

function initials(value) {
  return String(value).trim().split(/\s+/).slice(0, 2).map((part) => part[0]?.toUpperCase() || "").join("");
}

async function api(path, options = {}) {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), API_TIMEOUT_MS);
  const headers = new Headers(options.headers || {});
  if (options.body && !headers.has("Content-Type")) headers.set("Content-Type", "application/json");

  let response;
  try {
    response = await fetch(path, { ...options, headers, signal: controller.signal });
  } catch (error) {
    if (error.name === "AbortError") throw new Error("The request timed out. Please try again.");
    throw new Error("Could not reach BankApp. Check that the server is running.");
  } finally {
    clearTimeout(timeout);
  }

  const payload = response.status === 204 ? null : await response.json().catch(() => null);
  if (!response.ok) {
    const error = new Error(payload?.error?.message || `Request failed with status ${response.status}.`);
    error.status = response.status;
    error.code = payload?.error?.code;
    throw error;
  }
  return payload;
}

function setAuthMode(mode) {
  state.authMode = mode;
  const registering = mode === "register";
  elements.loginTab.classList.toggle("active", !registering);
  elements.registerTab.classList.toggle("active", registering);
  elements.loginTab.setAttribute("aria-selected", String(!registering));
  elements.registerTab.setAttribute("aria-selected", String(registering));
  elements.authTitle.textContent = registering ? "Create your user" : "Sign in to BankApp";
  elements.authDescription.textContent = registering
    ? "Choose a username and a password with at least 12 characters."
    : "Use your username and password to open your dashboard.";
  elements.authHint.textContent = registering
    ? "New registrations always receive standard user access."
    : "Admin access is configured by the server owner.";
  elements.authSubmit.textContent = registering ? "Create user" : "Sign in";
  elements.authPassword.autocomplete = registering ? "new-password" : "current-password";
}

function showAuth() {
  state.user = null;
  state.accounts = [];
  state.users = [];
  elements.appShell.hidden = true;
  elements.authScreen.hidden = false;
  elements.authPassword.value = "";
  requestAnimationFrame(() => elements.authUsername.focus());
}

async function showApp(user) {
  state.user = user;
  state.activity = readActivity();
  elements.authScreen.hidden = true;
  elements.appShell.hidden = false;
  elements.sidebarUsername.textContent = user.username;
  elements.sidebarRole.textContent = user.role === "admin" ? "Administrator" : "User access";
  elements.sidebarAvatar.textContent = initials(user.username) || "U";
  elements.balanceScope.textContent = user.role === "admin" ? "All accounts" : "Your accounts";
  elements.accountsEyebrow.textContent = user.role === "admin" ? "System portfolio" : "Your portfolio";
  for (const element of document.querySelectorAll(".admin-only")) {
    element.hidden = user.role !== "admin";
  }
  renderActivity();
  await loadDashboard();
}

function setConnection(online) {
  elements.statusDot.classList.toggle("online", online);
  elements.statusDot.classList.toggle("offline", !online);
  elements.connectionLabel.textContent = online ? "Protected" : "Unavailable";
  elements.serviceStatus.textContent = online ? "Online" : "Offline";
}

async function loadDashboard({ quiet = false } = {}) {
  if (!quiet) {
    elements.accountList.innerHTML = `<div class="empty-state loading-state"><span class="loader"></span><p>Loading accounts…</p></div>`;
  }
  try {
    const requests = [api("/api/accounts")];
    if (state.user.role === "admin") requests.push(api("/api/admin/users"));
    const [accounts, users = []] = await Promise.all(requests);
    state.accounts = accounts;
    state.users = users;
    setConnection(true);
    renderDashboard();
  } catch (error) {
    if (error.status === 401) {
      showAuth();
      showToast("Session ended", "Sign in again to continue.", true);
      return;
    }
    setConnection(false);
    elements.accountList.innerHTML = `<div class="empty-state"><p>We couldn't load the dashboard.</p><button class="button button-dark" type="button" data-retry>Try again</button></div>`;
    elements.accountList.querySelector("[data-retry]")?.addEventListener("click", () => loadDashboard());
    showToast("Connection problem", error.message, true);
  }
}

function renderDashboard() {
  const total = state.accounts.reduce((sum, account) => sum + account.balance, 0);
  const largest = state.accounts.reduce((max, account) => Math.max(max, account.balance), 0);
  elements.totalBalance.textContent = formatMoney(total);
  elements.largestBalance.textContent = formatMoney(largest);
  elements.accountCount.textContent = state.accounts.length;
  elements.lastUpdated.textContent = `Updated ${new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`;
  renderAccounts();
  renderTransferOptions();
  if (state.user.role === "admin") renderAdminPanel();
}

function usernameForAccount(account) {
  return state.users.find((user) => user.id === account.user_id)?.username || (account.user_id ? `User #${account.user_id}` : "Legacy account");
}

function renderAccounts() {
  if (state.accounts.length === 0) {
    elements.accountList.innerHTML = `<div class="empty-state"><p>No accounts yet. Create the first one to start using the demo.</p><button class="button button-dark" type="button" data-create-first>Create account</button></div>`;
    elements.accountList.querySelector("[data-create-first]")?.addEventListener("click", openCreateDialog);
    return;
  }

  elements.accountList.innerHTML = state.accounts.map((account) => {
    const userLabel = state.user.role === "admin" ? ` · ${escapeHTML(usernameForAccount(account))}` : "";
    const deleteButton = state.user.role === "admin"
      ? `<button class="mini-button danger" type="button" data-delete-account="${account.id}" data-short-label="×" aria-label="Delete ${escapeHTML(account.owner)}">Delete</button>`
      : "";
    return `<article class="account-row">
      <span class="account-avatar" aria-hidden="true">${escapeHTML(initials(account.owner))}</span>
      <div class="account-details"><strong>${escapeHTML(account.owner)}</strong><span>Account ···· ${String(account.id).padStart(4, "0")}${userLabel}</span></div>
      <strong class="account-balance">${formatMoney(account.balance)}</strong>
      <div class="account-actions">
        <button class="mini-button" type="button" data-operation="deposit" data-account-id="${account.id}" data-short-label="+">+ Add</button>
        <button class="mini-button" type="button" data-operation="withdraw" data-account-id="${account.id}" data-short-label="−">− Take</button>
        ${deleteButton}
      </div>
    </article>`;
  }).join("");
}

function renderTransferOptions() {
  const previousFrom = Number(elements.transferFrom.value);
  const previousTo = Number(elements.transferTo.value);
  const options = state.accounts.map((account) => `<option value="${account.id}">${escapeHTML(account.owner)} · ${formatMoney(account.balance)}</option>`).join("");
  elements.transferFrom.innerHTML = options || '<option value="">No accounts available</option>';
  elements.transferTo.innerHTML = options || '<option value="">No accounts available</option>';
  if (state.accounts.some((account) => account.id === previousFrom)) elements.transferFrom.value = String(previousFrom);
  if (state.accounts.some((account) => account.id === previousTo)) elements.transferTo.value = String(previousTo);
  else if (state.accounts.length > 1) elements.transferTo.selectedIndex = 1;
  const submit = elements.transferForm.querySelector('button[type="submit"]');
  submit.disabled = state.accounts.length < 2;
  elements.transferHint.textContent = state.accounts.length < 2 ? "Create at least two accounts to make a transfer." : "Both balances update in one database transaction.";
}

function renderAdminPanel() {
  elements.adminUserCount.textContent = state.users.length;
  elements.adminAccountCount.textContent = state.accounts.length;
  elements.adminUserList.innerHTML = state.users.map((user) => {
    const accountCount = state.accounts.filter((account) => account.user_id === user.id).length;
    const joined = new Date(user.created_at).toLocaleDateString([], { year: "numeric", month: "short", day: "numeric" });
    return `<tr><td><span class="table-user"><b>${escapeHTML(initials(user.username))}</b><strong>${escapeHTML(user.username)}</strong></span></td><td><span class="table-role ${user.role}">${escapeHTML(user.role)}</span></td><td>${escapeHTML(joined)}</td><td>${accountCount}</td></tr>`;
  }).join("");
}

function openCreateDialog() {
  elements.createForm.reset();
  elements.createDialog.showModal();
  requestAnimationFrame(() => elements.ownerInput.focus());
}

function openMoneyDialog(operation, accountID) {
  const account = state.accounts.find((item) => item.id === accountID);
  if (!account) return;
  state.operation = operation;
  state.accountID = accountID;
  elements.moneyForm.reset();
  elements.moneyTitle.textContent = operation === "deposit" ? "Add money" : "Withdraw money";
  elements.moneyEyebrow.textContent = operation === "deposit" ? "Grow the balance" : "Take from balance";
  elements.moneySubmit.textContent = operation === "deposit" ? "Add money" : "Withdraw";
  elements.selectedAccount.innerHTML = `<strong>${escapeHTML(account.owner)}</strong><span>${formatMoney(account.balance)} available</span>`;
  elements.moneyDialog.showModal();
  requestAnimationFrame(() => elements.moneyAmount.focus());
}

function openDeleteDialog(accountID) {
  const account = state.accounts.find((item) => item.id === accountID);
  if (!account || state.user.role !== "admin") return;
  state.deleteAccountID = accountID;
  elements.deleteCopy.textContent = `${account.owner} currently holds ${formatMoney(account.balance)}. This action cannot be undone.`;
  elements.deleteDialog.showModal();
}

function setBusy(button, busy, busyLabel = "Working…") {
  if (busy) {
    button.dataset.originalLabel = button.textContent;
    button.textContent = busyLabel;
    button.disabled = true;
  } else {
    button.textContent = button.dataset.originalLabel || button.textContent;
    button.disabled = false;
  }
}

function activityStorageKey() {
  return `bankapp-activity-${state.user?.id || "guest"}`;
}

function readActivity() {
  try {
    const activity = JSON.parse(sessionStorage.getItem(activityStorageKey()) || "[]");
    return Array.isArray(activity) ? activity.slice(0, 8) : [];
  } catch {
    return [];
  }
}

function saveActivity() {
  try { sessionStorage.setItem(activityStorageKey(), JSON.stringify(state.activity)); } catch { /* Optional browser storage. */ }
}

function recordActivity(type, title, detail) {
  state.activity.unshift({ id: globalThis.crypto?.randomUUID?.() || `${Date.now()}-${Math.random()}`, type, title, detail, time: new Date().toISOString() });
  state.activity = state.activity.slice(0, 8);
  saveActivity();
  renderActivity();
}

function renderActivity() {
  if (state.activity.length === 0) {
    elements.activityList.innerHTML = `<div class="empty-activity"><span>◎</span><p>Deposits, withdrawals, transfers, and admin actions will appear here.</p></div>`;
    return;
  }
  const icons = { deposit: "+", withdraw: "−", transfer: "↗", account: "○", delete: "×" };
  elements.activityList.innerHTML = state.activity.map((item) => `<article class="activity-item"><span class="activity-icon" aria-hidden="true">${icons[item.type] || "·"}</span><div class="activity-copy"><strong>${escapeHTML(item.title)}</strong><span>${escapeHTML(item.detail)}</span></div><time class="activity-time" datetime="${item.time}">${new Date(item.time).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}</time></article>`).join("");
}

function showToast(title, message, isError = false) {
  const toast = document.createElement("div");
  toast.className = `toast${isError ? " error" : ""}`;
  toast.innerHTML = `<div><strong>${escapeHTML(title)}</strong><span>${escapeHTML(message)}</span></div>`;
  elements.toastRegion.append(toast);
  setTimeout(() => toast.remove(), 4200);
}

elements.loginTab.addEventListener("click", () => setAuthMode("login"));
elements.registerTab.addEventListener("click", () => setAuthMode("register"));
elements.authForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  setBusy(elements.authSubmit, true, state.authMode === "register" ? "Creating…" : "Signing in…");
  try {
    const payload = await api(`/api/auth/${state.authMode}`, { method: "POST", body: JSON.stringify({ username: elements.authUsername.value.trim(), password: elements.authPassword.value }) });
    elements.authForm.reset();
    await showApp(payload.user);
    showToast(state.authMode === "register" ? "User created" : "Welcome back", `Signed in as ${payload.user.username}.`);
  } catch (error) {
    showToast(state.authMode === "register" ? "Could not create user" : "Sign in failed", error.message, true);
  } finally {
    setBusy(elements.authSubmit, false);
    setAuthMode(state.authMode);
  }
});

document.querySelector("#logout-button").addEventListener("click", async () => {
  try { await api("/api/auth/logout", { method: "POST" }); } catch { /* Clear the local view even if the session already expired. */ }
  showAuth();
});
document.querySelector("#open-create-account").addEventListener("click", openCreateDialog);
document.querySelector("#refresh-accounts").addEventListener("click", () => loadDashboard({ quiet: true }));

elements.accountList.addEventListener("click", (event) => {
  const operationButton = event.target.closest("[data-operation]");
  if (operationButton) openMoneyDialog(operationButton.dataset.operation, Number(operationButton.dataset.accountId));
  const deleteButton = event.target.closest("[data-delete-account]");
  if (deleteButton) openDeleteDialog(Number(deleteButton.dataset.deleteAccount));
});

elements.createForm.addEventListener("submit", async (event) => {
  if (event.submitter?.value === "cancel") return;
  event.preventDefault();
  setBusy(elements.createSubmit, true, "Creating…");
  try {
    const account = await api("/api/accounts", { method: "POST", body: JSON.stringify({ owner: elements.ownerInput.value.trim() }) });
    elements.createDialog.close();
    recordActivity("account", "Account created", account.owner);
    showToast("Account created", `${account.owner} is ready.`);
    await loadDashboard({ quiet: true });
  } catch (error) { showToast("Could not create account", error.message, true); }
  finally { setBusy(elements.createSubmit, false); }
});

elements.moneyForm.addEventListener("submit", async (event) => {
  if (event.submitter?.value === "cancel") return;
  event.preventDefault();
  setBusy(elements.moneySubmit, true);
  try {
    const amount = amountToCents(elements.moneyAmount.value);
    const account = state.accounts.find((item) => item.id === state.accountID);
    await api(`/api/accounts/${state.accountID}/${state.operation}`, { method: "POST", body: JSON.stringify({ amount }) });
    elements.moneyDialog.close();
    const pastTense = state.operation === "deposit" ? "Deposited" : "Withdrew";
    recordActivity(state.operation, `${pastTense} ${formatMoney(amount)}`, account.owner);
    showToast("Balance updated", `${account.owner} was updated.`);
    await loadDashboard({ quiet: true });
  } catch (error) { showToast("Could not update balance", error.message, true); }
  finally { setBusy(elements.moneySubmit, false); }
});

elements.transferForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const submit = elements.transferForm.querySelector('button[type="submit"]');
  setBusy(submit, true, "Sending…");
  try {
    const fromID = Number(elements.transferFrom.value);
    const toID = Number(elements.transferTo.value);
    const amount = amountToCents(elements.transferAmount.value);
    if (fromID === toID) throw new Error("Choose two different accounts.");
    const from = state.accounts.find((account) => account.id === fromID);
    const to = state.accounts.find((account) => account.id === toID);
    await api("/api/transfers", { method: "POST", body: JSON.stringify({ from_account_id: fromID, to_account_id: toID, amount }) });
    elements.transferAmount.value = "";
    recordActivity("transfer", `Transferred ${formatMoney(amount)}`, `${from.owner} → ${to.owner}`);
    showToast("Transfer complete", `${formatMoney(amount)} moved to ${to.owner}.`);
    await loadDashboard({ quiet: true });
  } catch (error) { showToast("Transfer failed", error.message, true); }
  finally { setBusy(submit, false); submit.disabled = state.accounts.length < 2; }
});

elements.deleteForm.addEventListener("submit", async (event) => {
  if (event.submitter?.value === "cancel") return;
  event.preventDefault();
  const account = state.accounts.find((item) => item.id === state.deleteAccountID);
  setBusy(elements.deleteSubmit, true, "Deleting…");
  try {
    await api(`/api/accounts/${state.deleteAccountID}`, { method: "DELETE" });
    elements.deleteDialog.close();
    recordActivity("delete", "Account deleted", account?.owner || `Account #${state.deleteAccountID}`);
    showToast("Account deleted", `${account?.owner || "The account"} was removed.`);
    await loadDashboard({ quiet: true });
  } catch (error) { showToast("Could not delete account", error.message, true); }
  finally { setBusy(elements.deleteSubmit, false); }
});

document.querySelector("#swap-accounts").addEventListener("click", () => {
  const from = elements.transferFrom.value;
  elements.transferFrom.value = elements.transferTo.value;
  elements.transferTo.value = from;
});
document.querySelector("#clear-activity").addEventListener("click", () => {
  state.activity = [];
  try { sessionStorage.removeItem(activityStorageKey()); } catch { /* Optional browser storage. */ }
  renderActivity();
});
for (const dialog of document.querySelectorAll("dialog")) {
  dialog.addEventListener("click", (event) => { if (event.target === dialog) dialog.close(); });
}

document.querySelector("#today-label").textContent = new Intl.DateTimeFormat("en-US", { weekday: "long", month: "long", day: "numeric" }).format(new Date());

async function bootstrap() {
  setAuthMode("login");
  try {
    const payload = await api("/api/auth/me");
    await showApp(payload.user);
  } catch {
    showAuth();
  }
}

bootstrap();
