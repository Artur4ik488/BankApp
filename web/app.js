const state = {
  user: null,
  accounts: [],
  users: [],
  operation: null,
  accountID: null,
  deleteAccountID: null,
  authMode: "login",
  activity: [],
  recipient: null,
  pendingTransfer: null,
  unconfirmedTransfer: null,
  receivingAccountID: 0,
  renameAccountID: null,
};

const MAX_MONEY_CENTS = 9_000_000_000_000_000n;
const API_TIMEOUT_MS = 10_000;
let dashboardRequest = 0;
let adminUsersRequest = null;
let adminUsersLoaded = false;
let adminAccountsLoaded = false;
let recipientRequest = 0;
let activityRequest = 0;

const elements = {
  authScreen: document.querySelector("#auth-screen"),
  appShell: document.querySelector("#app-shell"),
  authForm: document.querySelector("#auth-form"),
  authUsername: document.querySelector("#auth-username"),
  authPassword: document.querySelector("#auth-password"),
  authConfirm: document.querySelector("#auth-confirm"),
  authConfirmField: document.querySelector("#auth-confirm-field"),
  authFeedback: document.querySelector("#auth-feedback"),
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
  pageTitle: document.querySelector("#page-title"),
  dashboardFeedback: document.querySelector("#dashboard-feedback"),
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
  moneyFeedback: document.querySelector("#money-feedback"),
  selectedAccount: document.querySelector("#selected-account"),
  deleteDialog: document.querySelector("#delete-account-dialog"),
  deleteForm: document.querySelector("#delete-account-form"),
  deleteSubmit: document.querySelector("#delete-account-submit"),
  deleteCopy: document.querySelector("#delete-account-copy"),
  deleteFeedback: document.querySelector("#delete-account-feedback"),
  transferForm: document.querySelector("#transfer-form"),
  transferEmpty: document.querySelector("#transfer-empty"),
  transferFrom: document.querySelector("#transfer-from"),
  transferTo: document.querySelector("#transfer-to"),
  transferAmount: document.querySelector("#transfer-amount"),
  transferHint: document.querySelector("#transfer-hint"),
  ownDestination: document.querySelector("#transfer-own"),
  recipientDestination: document.querySelector("#transfer-recipient"),
  recipientInput: document.querySelector("#recipient-username"),
  recipientStatus: document.querySelector("#recipient-status"),
  findRecipient: document.querySelector("#find-recipient"),
  reviewButton: document.querySelector("#review-transfer"),
  reviewDialog: document.querySelector("#transfer-review-dialog"),
  reviewForm: document.querySelector("#transfer-review-form"),
  sendButton: document.querySelector("#send-transfer"),
  sendFeedback: document.querySelector("#send-feedback"),
  activityList: document.querySelector("#activity-list"),
  adminUserList: document.querySelector("#admin-user-list"),
  adminUserCount: document.querySelector("#admin-user-count"),
  adminUserFilter: document.querySelector("#admin-user-filter"),
  adminUsersFeedback: document.querySelector("#admin-users-feedback"),
  refreshAdminUsers: document.querySelector("#refresh-admin-users"),
  adminAccountList: document.querySelector("#admin-account-list"),
  adminFilter: document.querySelector("#admin-account-filter"),
  toastRegion: document.querySelector("#toast-region"),
  profileForm: document.querySelector("#profile-form"),
  receivingForm: document.querySelector("#receiving-form"),
  receivingAccount: document.querySelector("#receiving-account"),
  receiptDialog: document.querySelector("#receipt-dialog"),
  pendingNotice: document.querySelector("#pending-notice"),
  renameDialog: document.querySelector("#rename-dialog"),
  renameForm: document.querySelector("#rename-form"),
};

const currency = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" });
const passwordToggles = document.querySelectorAll("[data-password-toggle]");

function formatMoney(cents) {
  const exact = BigInt(cents);
  const fraction = String(exact % 100n).padStart(2, "0");
  return currency.formatToParts(exact / 100n).map((part) => part.type === "fraction" ? fraction : part.value).join("");
}

function amountToCents(value) {
  const normalized = value.trim().replace(",", ".").replace(/^\./, "0.");
  if (!/^\d{1,14}(\.\d{1,2})?$/.test(normalized)) {
    throw new Error("Enter a valid amount with no more than two decimal places.");
  }
  const [whole, fraction = ""] = normalized.split(".");
  const cents = BigInt(whole) * 100n + BigInt(fraction.padEnd(2, "0"));
  if (cents <= 0n || cents > MAX_MONEY_CENTS) {
    throw new Error("Enter an amount greater than zero and within the supported limit.");
  }
  return Number(cents);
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
  let payload;
  try {
    response = await fetch(path, { ...options, headers, signal: controller.signal });
    payload = response.status === 204 ? null : await response.json().catch((error) => {
      if (error.name === "AbortError" || response.ok) throw error;
      return null;
    });
  } catch (error) {
    if (error.name === "AbortError") throw new Error("The request timed out. Please try again.");
    throw new Error("Could not reach BankApp. Check that the server is running.");
  } finally {
    clearTimeout(timeout);
  }

  if (!response.ok) {
    const error = new Error(payload?.error?.message || `Request failed with status ${response.status}.`);
    error.status = response.status;
    error.code = payload?.error?.code;
    throw error;
  }
  return payload;
}

function setAuthMode(mode) {
  if (state.authMode !== mode) {
    clearAuthFeedback();
    clearAuthPasswords();
  }
  state.authMode = mode;
  const registering = mode === "register";
  elements.loginTab.classList.toggle("active", !registering);
  elements.registerTab.classList.toggle("active", registering);
  elements.loginTab.setAttribute("aria-selected", String(!registering));
  elements.registerTab.setAttribute("aria-selected", String(registering));
  elements.authTitle.textContent = registering ? "Create your user" : "Sign in to BankApp";
  elements.authDescription.textContent = registering
    ? "Choose a unique username with 3–32 letters (A–Z), digits, underscores, or hyphens."
    : "Use your username and password to open your dashboard.";
  elements.authHint.hidden = !registering;
  elements.authConfirmField.hidden = !registering;
  elements.authConfirm.disabled = !registering;
  elements.authSubmit.textContent = registering ? "Create user" : "Sign in";
  elements.authPassword.autocomplete = registering ? "new-password" : "current-password";
  if (registering) elements.authPassword.setAttribute("aria-describedby", "auth-hint");
  else elements.authPassword.removeAttribute("aria-describedby");
}

function setPasswordVisibility(button, visible) {
  const field = document.getElementById(button.getAttribute("aria-controls"));
  const action = `${visible ? "Hide" : "Show"} ${button.dataset.passwordToggle}`;
  field.type = visible ? "text" : "password";
  button.dataset.visible = String(visible);
  button.setAttribute("aria-label", action);
  button.title = action;
}

function clearAuthPasswords() {
  elements.authPassword.value = "";
  elements.authConfirm.value = "";
  for (const button of passwordToggles) setPasswordVisibility(button, false);
}

function clearAuthFeedback() {
  elements.authFeedback.textContent = "";
  for (const field of elements.authForm.querySelectorAll("[aria-invalid]")) {
    field.removeAttribute("aria-invalid");
    field.removeAttribute("aria-errormessage");
  }
}

function showAuthError(message, field) {
  elements.authFeedback.textContent = message;
  if (field) {
    field.setAttribute("aria-invalid", "true");
    field.setAttribute("aria-errormessage", "auth-feedback");
    field.focus();
  }
}

function showAuth() {
  state.user = null;
  state.accounts = [];
  state.users = [];
  state.activity = [];
  state.pendingTransfer = null;
  state.unconfirmedTransfer = null;
  state.receivingAccountID = 0;
  adminUsersLoaded = false;
  adminAccountsLoaded = false;
  resetRecipient();
  elements.transferForm.reset();
  elements.adminFilter.value = "";
  elements.adminUserFilter.value = "";
  elements.adminUsersFeedback.textContent = "";
  for (const dialog of document.querySelectorAll("dialog[open]")) dialog.close();
  elements.appShell.hidden = true;
  elements.authScreen.hidden = false;
  document.title = "Sign in · BankApp";
  elements.authForm.reset();
  clearAuthFeedback();
  clearAuthPasswords();
  setAuthMode("login");
  requestAnimationFrame(() => elements.authUsername.focus());
}

async function showApp(user) {
  state.user = user;
  state.unconfirmedTransfer = user.role === "user" ? readUnconfirmedTransfer() : null;
  elements.dashboardFeedback.textContent = "";
  elements.authScreen.hidden = true;
  elements.appShell.hidden = false;
  elements.sidebarUsername.textContent = user.username;
  elements.sidebarRole.textContent = user.role === "admin" ? "Administrator" : "User access";
  elements.sidebarAvatar.textContent = initials(user.username) || "U";
  document.querySelector("#today-label").textContent = `@${user.username}`;
  const admin = user.role === "admin";
  document.querySelector("#admin-nav").hidden = !admin;
  document.querySelector(".sidebar .brand").hash = admin ? "admin-panel" : "overview";
  for (const link of document.querySelectorAll(".customer-only")) link.hidden = admin;
  const page = renderPage();
  renderDashboard();
  renderActivity();
  renderProfile();
  if (admin) {
    void loadAdminUsers();
    void loadAdminLogs();
  }
  if (page === "activity") await loadActivity();
  else await loadDashboard();
}

function renderPage({ focus = false } = {}) {
  if (!state.user) return;
  const titles = { overview: "Overview", accounts: "Accounts", transfer: "Transfer", activity: "Activity", "admin-panel": "Admin panel" };
  let page = window.location.hash.slice(1);
  if (state.user.role === "admin") page = "admin-panel";
  else if (!Object.hasOwn(titles, page) || page === "admin-panel") page = "overview";
  if (window.location.hash && window.location.hash !== `#${page}`) {
    window.history.replaceState(null, "", `#${page}`);
  }
  for (const section of document.querySelectorAll("[data-page]")) section.hidden = section.id !== page;
  for (const link of document.querySelectorAll(".nav-link")) {
    const active = link.hash === `#${page}`;
    link.classList.toggle("active", active);
    if (active) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  }
  elements.pageTitle.textContent = titles[page];
  document.title = `${titles[page]} · BankApp`;
  if (focus) {
    window.scrollTo({ top: 0, behavior: "instant" });
    elements.pageTitle.focus({ preventScroll: true });
  }
  return page;
}

function ownAccounts() {
  return state.accounts.filter((account) => account.user_id === state.user?.id);
}

function setConnection(online) {
  elements.statusDot.classList.toggle("online", online);
  elements.statusDot.classList.toggle("offline", !online);
  elements.connectionLabel.textContent = online ? "Protected" : "Unavailable";
  elements.serviceStatus.textContent = online ? "Online" : "Offline";
}

async function loadDashboard({ quiet = false } = {}) {
  const user = state.user;
  if (!user) return;
  const request = ++dashboardRequest;
  if (!quiet) elements.dashboardFeedback.textContent = "Loading accounts…";
  try {
    const admin = user.role === "admin";
    const [accounts, receiving] = await Promise.all([
      api(admin ? "/api/admin/accounts" : "/api/accounts"),
      admin ? null : api("/api/receiving-account"),
    ]);
    if (request !== dashboardRequest || user !== state.user) return;
    state.accounts = accounts;
    if (admin) adminAccountsLoaded = true;
    else state.receivingAccountID = receiving.account_id;
    elements.dashboardFeedback.textContent = "";
    setConnection(true);
    renderDashboard();
  } catch (error) {
    if (request !== dashboardRequest || user !== state.user) return;
    if (adminSessionChanged(error, user) || handleExpiredSession(error, user)) return;
    setConnection(false);
    elements.dashboardFeedback.textContent = `Could not refresh accounts. ${error.message}`;
  }
}

function adminSessionChanged(error, user) {
  if (state.user !== user || user.role !== "admin" || error.status !== 403) return false;
  showAuth();
  showAuthError("This browser switched to a customer session. Sign in as an administrator to continue.");
  return true;
}

async function loadAdminUsers() {
  const user = state.user;
  if (user?.role !== "admin" || adminUsersRequest === user) return;
  adminUsersRequest = user;
  elements.refreshAdminUsers.disabled = true;
  if (!adminUsersLoaded) elements.adminUsersFeedback.textContent = "Loading registered users…";
  try {
    const users = await api("/api/admin/users");
    if (user !== state.user) return;
    elements.adminUsersFeedback.textContent = "";
    if (adminUsersLoaded && JSON.stringify(users) === JSON.stringify(state.users)) return;
    state.users = users;
    adminUsersLoaded = true;
    renderAdminUsers();
    if (adminAccountsLoaded) renderAdminAccounts();
  } catch (error) {
    if (adminSessionChanged(error, user) || handleExpiredSession(error, user)) return;
    elements.adminUsersFeedback.textContent = `Could not refresh registered users. ${error.message}`;
  } finally {
    if (adminUsersRequest === user) {
      adminUsersRequest = null;
      elements.refreshAdminUsers.disabled = false;
    }
  }
}

function renderDashboard() {
  if (state.user.role === "admin") {
    renderAdminAccounts();
    renderAdminUsers();
    return;
  }
  const accounts = ownAccounts();
  const total = accounts.reduce((sum, account) => sum + BigInt(account.balance), 0n);
  const largest = accounts.reduce((max, account) => Math.max(max, account.balance), 0);
  elements.totalBalance.textContent = formatMoney(total);
  elements.largestBalance.textContent = formatMoney(largest);
  elements.accountCount.textContent = accounts.length;
  elements.lastUpdated.textContent = `Updated ${new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}`;
  renderAccounts();
  renderTransferOptions();
}

function usernameForAccount(account) {
  return state.users.find((user) => user.id === account.user_id)?.username || (account.user_id ? `User #${account.user_id}` : "Legacy account");
}

function renderAccounts() {
  const accounts = ownAccounts();
  elements.receivingForm.hidden = accounts.length === 0;
  fillAccountSelect(elements.receivingAccount, accounts);
  if (state.receivingAccountID) elements.receivingAccount.value = String(state.receivingAccountID);
  if (accounts.length === 0) {
    elements.accountList.innerHTML = `<div class="empty-state"><p>No accounts yet. Create the first one to start using the demo.</p><button class="button button-dark" type="button" data-create-first>Create account</button></div>`;
    elements.accountList.querySelector("[data-create-first]")?.addEventListener("click", openCreateDialog);
    return;
  }

  elements.accountList.innerHTML = accounts.map((account) => renderAccountRow(account,
    `<button class="mini-button" type="button" data-transfer-account="${account.id}">Transfer</button>
     <button class="mini-button" type="button" data-operation="withdraw" data-account-id="${account.id}">Withdraw</button>`
  )).join("");
}

function renderAccountRow(account, actions, owner = "") {
  return `<article class="account-row">
    <span class="account-avatar" aria-hidden="true">${escapeHTML(initials(account.owner))}</span>
    <div class="account-details"><strong>${escapeHTML(account.owner)}</strong><span>#${account.id}${owner ? ` · ${escapeHTML(owner)}` : ""}</span></div>
    <strong class="account-balance">${formatMoney(account.balance)}</strong>
    <div class="account-actions">${actions}</div>
  </article>`;
}

function transferMode() {
  return elements.transferForm.elements.namedItem("transfer-mode").value;
}

function renderTransferOptions() {
  const accounts = ownAccounts();
  const own = transferMode() === "own";
  const pending = Boolean(state.unconfirmedTransfer);
  elements.pendingNotice.hidden = !pending;
  elements.transferForm.hidden = pending || accounts.length === 0;
  elements.transferEmpty.hidden = pending || accounts.length !== 0;
  elements.ownDestination.hidden = !own;
  elements.transferTo.disabled = !own;
  elements.recipientDestination.hidden = own;
  elements.recipientInput.disabled = own;
  fillAccountSelect(elements.transferFrom, accounts);
  fillAccountSelect(elements.transferTo, accounts.filter((account) => String(account.id) !== elements.transferFrom.value));
  elements.reviewButton.disabled = accounts.length < (own ? 2 : 1);
  const source = accounts.find((account) => String(account.id) === elements.transferFrom.value);
  if (own && accounts.length === 1) {
    elements.transferHint.textContent = "Create a second account for this option, or choose Another user.";
  } else if (source?.balance === 0) {
    elements.transferHint.textContent = "This account has no funds. Choose a funded account or ask an administrator to add demo funds.";
  } else {
    elements.transferHint.textContent = "";
  }
}

function fillAccountSelect(select, accounts) {
  const previous = select.value;
  select.innerHTML = accounts.map((account) =>
    `<option value="${account.id}">${escapeHTML(account.owner)} (#${account.id}) · ${formatMoney(account.balance)}</option>`
  ).join("") || '<option value="">No accounts available</option>';
  if (accounts.some((account) => String(account.id) === previous)) select.value = previous;
}

function renderAdminAccounts() {
  if (!adminAccountsLoaded) {
    elements.adminAccountList.replaceChildren();
    return;
  }
  const query = elements.adminFilter.value.trim().toLowerCase().replace(/^[@#]/, "");
  const accounts = state.accounts.filter((account) => {
    if (/^\d+$/.test(query)) return String(account.id) === query;
    return [account.owner, usernameForAccount(account)].some((value) => value.toLowerCase().includes(query));
  });
  elements.adminAccountList.innerHTML = accounts.map((account) => renderAccountRow(account, `
    <button class="mini-button" type="button" data-operation="credit" data-account-id="${account.id}">Add balance</button>
    <button class="mini-button" type="button" data-rename-account="${account.id}">Rename</button>
    <button class="mini-button danger" type="button" data-delete-account="${account.id}" ${account.balance === 0 ? "" : "disabled"}>
      ${account.balance === 0 ? "Close account" : "Balance must be zero"}
    </button>`,
    usernameForAccount(account)
  )).join("") || '<p class="form-hint">No matching accounts.</p>';
}

function renderAdminUsers() {
  elements.adminUserCount.textContent = adminUsersLoaded ? `(${state.users.length})` : "";
  if (!adminUsersLoaded) {
    elements.adminUserList.replaceChildren();
    return;
  }
  const query = elements.adminUserFilter.value.trim().toLowerCase();
  const nameOf = (user) => [user.first_name, user.middle_name, user.last_name].filter(Boolean).join(" ");
  const matches = state.users.filter((user) => {
    if (query.startsWith("#")) return String(user.id) === query.slice(1);
    if (query.startsWith("@")) return user.username.toLowerCase().includes(query.slice(1));
    return String(user.id) === query || [user.username, nameOf(user)].some((value) => value.toLowerCase().includes(query));
  }).reverse();
  const accountCounts = new Map();
  for (const account of state.accounts) accountCounts.set(account.user_id, (accountCounts.get(account.user_id) || 0) + 1);
  elements.adminUserList.innerHTML = matches.map((user) => {
    const joined = new Date(user.created_at).toLocaleDateString([], { year: "numeric", month: "short", day: "numeric" });
    const name = nameOf(user);
    const role = user.role === "admin" ? "Administrator" : "Customer";
    const count = adminAccountsLoaded ? (accountCounts.get(user.id) || 0) : "—";
    return `<tr>
      <td><span class="table-user"><strong>@${escapeHTML(user.username)}</strong><small>${name ? `${escapeHTML(name)} · ` : ""}#${user.id}</small></span></td>
      <td><span class="table-role ${user.role === "admin" ? "admin" : "user"}">${role}</span></td>
      <td>${escapeHTML(joined)}</td><td>${count}</td>
    </tr>`;
  }).join("") || `<tr><td colspan="4">${query ? "No users match your search." : "No registered users yet."}</td></tr>`;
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
  document.querySelector("#credit-reason-field").hidden = operation !== "credit";
  document.querySelector("#credit-reason").disabled = operation !== "credit";
  elements.moneyTitle.textContent = operation === "credit" ? "Add balance" : "Withdraw money";
  elements.moneyEyebrow.textContent = operation === "credit" ? "Admin credit" : "Your account";
  elements.moneySubmit.textContent = operation === "credit" ? "Add balance" : "Withdraw";
  elements.moneyFeedback.textContent = "";
  const owner = operation === "credit" ? ` · ${usernameForAccount(account)}` : "";
  elements.selectedAccount.innerHTML = `<strong>${escapeHTML(account.owner)} (#${account.id})${escapeHTML(owner)}</strong><span>${formatMoney(account.balance)} available</span>`;
  elements.moneyDialog.showModal();
  requestAnimationFrame(() => elements.moneyAmount.focus());
}

function openDeleteDialog(accountID) {
  const account = state.accounts.find((item) => item.id === accountID);
  if (!account || account.balance !== 0 || state.user.role !== "admin") return;
  state.deleteAccountID = accountID;
  elements.deleteForm.reset();
  elements.deleteCopy.textContent = `${account.owner} (#${account.id}) is empty and will be permanently closed. Any saved activity stays visible to its owner.`;
  elements.deleteFeedback.textContent = "";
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
    delete button.dataset.originalLabel;
  }
}

async function loadActivity() {
  const user = state.user;
  if (user?.role !== "user") return;
  const request = ++activityRequest;
  elements.dashboardFeedback.textContent = "";
  try {
    const activity = await api("/api/activity");
    if (request !== activityRequest || user !== state.user) return;
    state.activity = activity;
    renderActivity();
  } catch (error) {
    if (request !== activityRequest || handleExpiredSession(error, user)) return;
    elements.dashboardFeedback.textContent = `Could not refresh activity. ${error.message}`;
  }
}

function renderActivity() {
  if (state.activity.length === 0) {
    elements.activityList.innerHTML = `<div class="empty-activity"><p>New credits, withdrawals, and transfers will appear here.</p></div>`;
    return;
  }
  const labels = { credit: "Admin credit", withdrawal: "Withdrawal", sent: "Transfer sent", received: "Transfer received" };
  elements.activityList.innerHTML = state.activity.map((item) => {
    const sign = item.kind === "credit" || item.kind === "received" ? "+" : "−";
    const timestamp = new Date(item.created_at).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
    return `<article class="activity-item">
      <div class="activity-copy">
        <strong>${labels[item.kind]}</strong>
        <span>${escapeHTML(item.account_name)} (#${item.account_id})</span>
      </div>
      <time class="activity-time" datetime="${escapeHTML(item.created_at)}">${escapeHTML(timestamp)}</time>
      <div class="activity-amount">
        <strong>${sign}${formatMoney(item.amount)}</strong>
        ${item.reference ? `<button class="text-button" type="button" data-receipt="${escapeHTML(item.reference)}">Receipt</button>` : ""}
      </div>
    </article>`;
  }).join("");
}

function fullName(person) {
  return [person.first_name, person.middle_name, person.last_name].filter(Boolean).join(" ");
}

function recipientLabel(person) {
  return `${fullName(person)} (@${person.username}) · Customer #${person.id} · Account #${person.account_id}`;
}

function renderProfile() {
  if (state.user.role !== "user") return;
  document.querySelector("#customer-id").textContent = `Customer #${state.user.id}`;
  for (const name of ["first_name", "middle_name", "last_name"]) {
    elements.profileForm.elements.namedItem(name).value = state.user[name] || "";
  }
  document.querySelector("#profile-feedback").textContent = "";
}

async function loadAdminLogs() {
  const user = state.user;
  if (user?.role !== "admin") return;
  const [audit, errors] = await Promise.allSettled([api("/api/admin/audit"), api("/api/admin/errors")]);
  if (state.user !== user) return;
  const auditList = document.querySelector("#admin-audit-list");
  const errorList = document.querySelector("#admin-error-list");
  if (audit.status === "rejected" && handleExpiredSession(audit.reason, user)) return;
  const date = (value) => escapeHTML(new Date(value).toLocaleString());
  const empty = (message) => `<p class="form-hint">${message}</p>`;
  auditList.innerHTML = audit.status === "fulfilled" ? audit.value.map((entry) => `
    <article class="record-row">
      <div>
        <strong>${escapeHTML(entry.action)} · Account #${entry.account_id}</strong>
        <p>${escapeHTML(entry.account_name)} ${entry.amount ? formatMoney(entry.amount) : ""}</p>
        <p>Reason: ${escapeHTML(entry.reason)}</p>
      </div>
      <div><strong>${escapeHTML(entry.outcome.replaceAll("_", " "))}</strong><p>@${escapeHTML(entry.username)} · ${date(entry.created_at)}</p></div>
    </article>`).join("") || empty("No account changes recorded yet.") : empty("Could not load the audit log.");
  errorList.innerHTML = errors.status === "fulfilled" ? errors.value.map((entry) => `
    <article class="record-row">
      <strong>HTTP ${entry.status} · ${escapeHTML(entry.route)}</strong>
      <span>${date(entry.created_at)}</span>
    </article>`).join("") || empty("No server errors recorded since startup.") : empty("Could not load server errors.");
}

function setUnconfirmedTransfer(transfer) {
  state.unconfirmedTransfer = transfer;
  try {
    const key = `bankapp:unconfirmed:${state.user.id}`;
    if (transfer) sessionStorage.setItem(key, JSON.stringify(transfer));
    else sessionStorage.removeItem(key);
  } catch {
    // The request can still be retried while the current page stays open.
  }
  renderTransferOptions();
}

function readUnconfirmedTransfer() {
  try {
    return JSON.parse(sessionStorage.getItem(`bankapp:unconfirmed:${state.user.id}`)) || null;
  } catch {
    return null;
  }
}

function openTransferReview(transfer) {
  state.pendingTransfer = transfer;
  document.querySelector("#review-from").textContent = transfer.fromLabel;
  document.querySelector("#review-to").textContent = transfer.toLabel;
  document.querySelector("#review-amount").textContent = formatMoney(transfer.body.amount);
  elements.sendFeedback.textContent = "";
  elements.sendButton.textContent = state.unconfirmedTransfer ? "Retry transfer" : "Send money";
  elements.reviewDialog.showModal();
}

function showReceipt(receipt) {
  document.querySelector("#receipt-reference").textContent = receipt.reference;
  document.querySelector("#receipt-date").textContent = new Date(receipt.created_at).toLocaleString();
  document.querySelector("#receipt-from").textContent = `${receipt.source_name} (#${receipt.source_id})`;
  document.querySelector("#receipt-to").textContent = receipt.recipient
    ? recipientLabel(receipt.recipient) : `${receipt.target_name} (#${receipt.target_id})`;
  document.querySelector("#receipt-amount").textContent = formatMoney(receipt.amount);
  elements.receiptDialog.showModal();
}

function showToast(title, message, isError = false) {
  const toast = document.createElement("div");
  toast.className = `toast${isError ? " error" : ""}`;
  toast.innerHTML = `<div><strong>${escapeHTML(title)}</strong><span>${escapeHTML(message)}</span></div>`;
  elements.toastRegion.append(toast);
  setTimeout(() => toast.remove(), 4200);
}

function handleExpiredSession(error, user) {
  if (user !== state.user) return true;
  if (error.status !== 401) return false;
  showAuth();
  showToast("Session ended", "Sign in again to continue.", true);
  return true;
}

function resetRecipient() {
  recipientRequest++;
  state.recipient = null;
  setBusy(elements.findRecipient, false);
  elements.recipientStatus.textContent = "Enter the exact username they shared with you.";
}

async function findRecipient() {
  const query = elements.recipientInput.value.trim();
  if (!query) {
    elements.recipientInput.reportValidity();
    return;
  }
  const user = state.user;
  const request = ++recipientRequest;
  state.recipient = null;
  setBusy(elements.findRecipient, true, "Finding…");
  elements.recipientStatus.textContent = "";
  try {
    const recipient = await api(`/api/recipients/${encodeURIComponent(query)}`);
    if (request !== recipientRequest || user !== state.user) return;
    state.recipient = recipient;
    elements.recipientStatus.textContent = recipientLabel(recipient);
  } catch (error) {
    if (request !== recipientRequest || handleExpiredSession(error, user)) return;
    elements.recipientStatus.textContent = error.message;
  } finally {
    if (request === recipientRequest) setBusy(elements.findRecipient, false);
  }
}

elements.loginTab.addEventListener("click", () => setAuthMode("login"));
elements.registerTab.addEventListener("click", () => setAuthMode("register"));
elements.authForm.addEventListener("input", clearAuthFeedback);
for (const button of passwordToggles) {
  button.addEventListener("click", () => setPasswordVisibility(button, button.dataset.visible !== "true"));
}
elements.authForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (elements.authSubmit.disabled) return;
  clearAuthFeedback();
  const mode = state.authMode;
  const username = elements.authUsername.value.trim();
  const password = elements.authPassword.value;
  if (!username) return showAuthError("Enter your username.", elements.authUsername);
  if (!password) return showAuthError("Enter your password.", elements.authPassword);
  if (mode === "register") {
    if (!/^[A-Za-z0-9_-]{3,32}$/.test(username)) {
      return showAuthError("Use 3–32 letters (A–Z), digits, underscores, or hyphens.", elements.authUsername);
    }
    const length = [...password].length;
    if (length < 15 || length > 128) {
      return showAuthError("Use 15–128 characters for your password.", elements.authPassword);
    }
    if (password !== elements.authConfirm.value) {
      return showAuthError("Enter the same password in both fields.", elements.authConfirm);
    }
  }
  elements.loginTab.disabled = true;
  elements.registerTab.disabled = true;
  setBusy(elements.authSubmit, true, mode === "register" ? "Creating…" : "Signing in…");
  try {
    const payload = await api(`/api/auth/${mode}`, { method: "POST", body: JSON.stringify({ username, password }) });
    elements.authForm.reset();
    clearAuthFeedback();
    clearAuthPasswords();
    await showApp(payload.user);
    if (state.user === payload.user) showToast(mode === "register" ? "User created" : "Welcome back", `Signed in as ${payload.user.username}.`);
  } catch (error) {
    const errorFields = {
      invalid_username: elements.authUsername,
      username_taken: elements.authUsername,
      invalid_password: elements.authPassword,
      authentication_required: elements.authPassword,
    };
    showAuthError(error.message, errorFields[error.code]);
  } finally {
    elements.loginTab.disabled = false;
    elements.registerTab.disabled = false;
    setBusy(elements.authSubmit, false);
    setAuthMode(state.authMode);
  }
});

document.querySelector("#logout-button").addEventListener("click", async (event) => {
  const button = event.currentTarget;
  const user = state.user;
  setBusy(button, true, "Signing out…");
  try {
    await api("/api/auth/logout", { method: "POST" });
    if (state.user === user) showAuth();
  } catch (error) {
    if (!handleExpiredSession(error, user)) showToast("Could not sign out", error.message, true);
  } finally {
    setBusy(button, false);
  }
});
window.addEventListener("hashchange", () => {
  const page = renderPage({ focus: true });
  if (page === "activity") void loadActivity();
  else if (page) void loadDashboard({ quiet: true });
});
document.querySelector("#copy-username").addEventListener("click", async () => {
  const username = state.user.username;
  try {
    await navigator.clipboard.writeText(username);
    showToast("Username copied", `Share @${username} to receive money.`);
  } catch {
    showToast("Your username", username);
  }
});
document.querySelector("#open-create-account").addEventListener("click", openCreateDialog);
document.querySelector("#refresh-accounts").addEventListener("click", () => loadDashboard({ quiet: true }));
document.querySelector("#refresh-transfer").addEventListener("click", () => loadDashboard({ quiet: true }));
document.querySelector("#refresh-activity").addEventListener("click", loadActivity);
document.querySelector("#refresh-admin").addEventListener("click", () => loadDashboard());
document.querySelector("#refresh-logs").addEventListener("click", loadAdminLogs);
elements.refreshAdminUsers.addEventListener("click", loadAdminUsers);
elements.adminUserFilter.addEventListener("input", renderAdminUsers);
function refreshVisibleDirectory() {
  if (document.visibilityState === "visible") void loadAdminUsers();
}
window.addEventListener("focus", refreshVisibleDirectory);
document.addEventListener("visibilitychange", refreshVisibleDirectory);
setInterval(refreshVisibleDirectory, 15_000);
document.querySelector("#resume-transfer").addEventListener("click", () => {
  if (state.unconfirmedTransfer) openTransferReview(state.unconfirmedTransfer);
});
elements.adminFilter.addEventListener("input", renderAdminAccounts);

elements.profileForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const user = state.user;
  const button = elements.profileForm.querySelector('button[type="submit"]');
  const feedback = document.querySelector("#profile-feedback");
  if (button.disabled) return;
  setBusy(button, true, "Saving…");
  try {
    const body = Object.fromEntries(new FormData(elements.profileForm));
    const payload = await api("/api/profile", { method: "PUT", body: JSON.stringify(body) });
    if (state.user !== user) return;
    Object.assign(user, payload.user);
    renderProfile();
    feedback.textContent = "Profile saved.";
  } catch (error) {
    if (!handleExpiredSession(error, user)) feedback.textContent = error.message;
  } finally {
    setBusy(button, false);
  }
});

elements.receivingForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const user = state.user;
  const feedback = document.querySelector("#receiving-feedback");
  const button = elements.receivingForm.querySelector('button[type="submit"]');
  if (button.disabled) return;
  setBusy(button, true, "Saving…");
  try {
    const data = await api("/api/receiving-account", {
      method: "PUT", body: JSON.stringify({ account_id: Number(elements.receivingAccount.value) }),
    });
    if (state.user !== user) return;
    state.receivingAccountID = data.account_id;
    feedback.textContent = "Receiving account saved.";
  } catch (error) {
    if (!handleExpiredSession(error, user)) feedback.textContent = error.message;
  } finally {
    setBusy(button, false);
  }
});

elements.activityList.addEventListener("click", async (event) => {
  const button = event.target.closest("[data-receipt]");
  if (!button) return;
  const user = state.user;
  try {
    const receipt = await api(`/api/transfers/receipts/${encodeURIComponent(button.dataset.receipt)}`);
    if (state.user === user && !elements.receiptDialog.open) showReceipt(receipt);
  } catch (error) {
    if (!handleExpiredSession(error, user)) showToast("Receipt unavailable", error.message, true);
  }
});

function handleAccountAction(event) {
  const transferButton = event.target.closest("[data-transfer-account]");
  if (transferButton) {
    elements.transferForm.elements.namedItem("transfer-mode").value = ownAccounts().length > 1 ? "own" : "recipient";
    elements.transferFrom.value = transferButton.dataset.transferAccount;
    renderTransferOptions();
    window.location.hash = "transfer";
    return;
  }
  const operationButton = event.target.closest("[data-operation]");
  if (operationButton) openMoneyDialog(operationButton.dataset.operation, Number(operationButton.dataset.accountId));
  const renameButton = event.target.closest("[data-rename-account]");
  if (renameButton) {
    const account = state.accounts.find((item) => String(item.id) === renameButton.dataset.renameAccount);
    if (account) {
      state.renameAccountID = account.id;
      elements.renameForm.reset();
      document.querySelector("#rename-label").value = account.owner;
      document.querySelector("#rename-target").textContent = `Account #${account.id}`;
      document.querySelector("#rename-feedback").textContent = "";
      elements.renameDialog.showModal();
    }
  }
  const deleteButton = event.target.closest("[data-delete-account]");
  if (deleteButton) openDeleteDialog(Number(deleteButton.dataset.deleteAccount));
}
elements.accountList.addEventListener("click", handleAccountAction);
elements.adminAccountList.addEventListener("click", handleAccountAction);

elements.createForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (elements.createSubmit.disabled) return;
  const user = state.user;
  setBusy(elements.createSubmit, true, "Creating…");
  try {
    const account = await api("/api/accounts", { method: "POST", body: JSON.stringify({ owner: elements.ownerInput.value.trim() }) });
    if (state.user !== user) return;
    elements.createDialog.close();
    showToast("Account created", `${account.owner} is ready.`);
    await loadDashboard({ quiet: true });
  } catch (error) {
    if (!handleExpiredSession(error, user)) showToast("Could not create account", error.message, true);
  }
  finally { setBusy(elements.createSubmit, false); }
});

elements.moneyForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (elements.moneySubmit.disabled) return;
  const user = state.user;
  const { operation, accountID } = state;
  const credit = operation === "credit";
  elements.moneyFeedback.textContent = "";
  setBusy(elements.moneySubmit, true);
  try {
    const amount = amountToCents(elements.moneyAmount.value);
    const route = credit ? `/api/admin/accounts/${accountID}/credit` : `/api/accounts/${accountID}/withdraw`;
    const body = credit ? { amount, reason: document.querySelector("#credit-reason").value } : { amount };
    const account = await api(route, { method: "POST", body: JSON.stringify(body) });
    if (state.user !== user) return;
    elements.moneyDialog.close();
    showToast("Balance updated", `${account.owner} now has ${formatMoney(account.balance)}.`);
    await loadDashboard({ quiet: true });
  } catch (error) {
    if (!handleExpiredSession(error, user)) elements.moneyFeedback.textContent = error.message;
  }
  finally {
    setBusy(elements.moneySubmit, false);
    if (credit) void loadAdminLogs();
  }
});

elements.recipientInput.addEventListener("input", resetRecipient);
elements.findRecipient.addEventListener("click", findRecipient);
elements.transferForm.addEventListener("change", (event) => {
  if (event.target.name === "transfer-mode" || event.target === elements.transferFrom) renderTransferOptions();
});

elements.transferForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (elements.reviewButton.disabled || elements.findRecipient.disabled || state.unconfirmedTransfer) return;
  const user = state.user;
  const from = ownAccounts().find((account) => String(account.id) === elements.transferFrom.value);
  const own = transferMode() === "own";
  const to = ownAccounts().find((account) => String(account.id) === elements.transferTo.value);
  const amountInput = elements.transferAmount.value;
  const recipientInput = elements.recipientInput.value;
  try {
    const amount = amountToCents(amountInput);
    if (!from) throw new Error("Choose a source account.");
    if (amount > from.balance) throw new Error(`Only ${formatMoney(from.balance)} is available in this account. Refresh balances after a recent credit.`);
    if (own && (!to || from.id === to.id)) throw new Error("Choose a different destination account.");
    if (!own && !state.recipient) await findRecipient();
    if (user !== state.user || own !== (transferMode() === "own") ||
        String(from.id) !== elements.transferFrom.value || amountInput !== elements.transferAmount.value ||
        (!own && recipientInput !== elements.recipientInput.value)) return;
    const recipient = own ? null : state.recipient;
    if (!own && !recipient) return;
    const body = { from_account_id: from.id, amount };
    body.to_account_id = own ? to.id : recipient.account_id;
    if (!own) {
      body.username = recipient.username;
      body.recipient_id = recipient.id;
      body.reviewed_name = fullName(recipient);
    }
    const fromLabel = `${from.owner} (#${from.id})`;
    const toLabel = own ? `${to.owner} (#${to.id})` : recipientLabel(recipient);
    const key = Array.from(crypto.getRandomValues(new Uint8Array(24)), (byte) => byte.toString(16).padStart(2, "0")).join("");
    openTransferReview({ body, fromLabel, toLabel, key });
  } catch (error) {
    elements.transferHint.textContent = error.message;
  }
});

elements.reviewForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (!state.pendingTransfer || elements.sendButton.disabled) return;
  const user = state.user;
  const transfer = state.pendingTransfer;
  const { body, key } = transfer;
  const path = body.username ? "/api/transfers/recipient" : "/api/transfers";
  elements.sendFeedback.textContent = "";
  setBusy(elements.sendButton, true, "Sending…");
  setUnconfirmedTransfer(transfer);
  try {
    const result = await api(path, {
      method: "POST", headers: { "Idempotency-Key": key }, body: JSON.stringify(body),
    });
    if (!result?.receipt) throw new Error("The server did not return a receipt.");
    if (user !== state.user) return;
    setUnconfirmedTransfer(null);
    state.pendingTransfer = null;
    elements.reviewDialog.close();
    elements.transferAmount.value = "";
    showReceipt(result.receipt);
    await loadDashboard({ quiet: true });
  } catch (error) {
    if (handleExpiredSession(error, user)) return;
    if (error.status >= 400 && error.status < 500 && error.status !== 408 && error.status !== 429) {
      setUnconfirmedTransfer(null);
      state.pendingTransfer = null;
      elements.reviewDialog.close();
      if (error.code === "recipient_changed") resetRecipient();
      elements.transferHint.textContent = error.message;
    } else {
      elements.sendFeedback.textContent = "Confirmation was interrupted. Retry this transfer to get the final result.";
    }
  } finally {
    setBusy(elements.sendButton, false);
    if (state.unconfirmedTransfer) elements.sendButton.textContent = "Retry transfer";
  }
});

elements.deleteForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  if (elements.deleteSubmit.disabled) return;
  const user = state.user;
  const accountID = state.deleteAccountID;
  const account = state.accounts.find((item) => item.id === accountID);
  setBusy(elements.deleteSubmit, true, "Closing…");
  try {
    const body = {
      reason: document.querySelector("#close-reason").value,
      confirm_account_id: Number(document.querySelector("#confirm-account-id").value),
    };
    await api(`/api/admin/accounts/${accountID}`, { method: "DELETE", body: JSON.stringify(body) });
    if (state.user !== user) return;
    elements.deleteDialog.close();
    showToast("Account closed", `${account?.owner || "The account"} was closed.`);
    await loadDashboard({ quiet: true });
  } catch (error) {
    if (!handleExpiredSession(error, user)) elements.deleteFeedback.textContent = error.message;
  }
  finally {
    setBusy(elements.deleteSubmit, false);
    void loadAdminLogs();
  }
});

elements.renameForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const user = state.user;
  const button = elements.renameForm.querySelector('button[type="submit"]');
  if (button.disabled) return;
  setBusy(button, true, "Saving…");
  try {
    const body = {
      name: document.querySelector("#rename-label").value,
      reason: document.querySelector("#rename-reason").value,
    };
    await api(`/api/admin/accounts/${state.renameAccountID}`, { method: "PATCH", body: JSON.stringify(body) });
    if (state.user !== user) return;
    elements.renameDialog.close();
    await loadDashboard({ quiet: true });
  } catch (error) {
    if (!handleExpiredSession(error, user)) document.querySelector("#rename-feedback").textContent = error.message;
  } finally {
    setBusy(button, false);
    void loadAdminLogs();
  }
});

for (const dialog of document.querySelectorAll("dialog")) {
  const isPending = () => Boolean(dialog.querySelector("button:disabled"));
  dialog.addEventListener("click", (event) => {
    if ((event.target === dialog || event.target.closest("[data-close-dialog]")) && !isPending()) dialog.close();
  });
  dialog.addEventListener("cancel", (event) => { if (isPending()) event.preventDefault(); });
}

async function bootstrap() {
  setAuthMode("login");
  elements.authSubmit.disabled = true;
  try {
    const payload = await api("/api/auth/me");
    await showApp(payload.user);
  } catch {
    showAuth();
  } finally {
    elements.authSubmit.disabled = false;
  }
}

bootstrap();
