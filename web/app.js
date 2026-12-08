"use strict";
const $ = (selector) => document.querySelector(selector);
const viewState = {
    csrf: "", user: null, ai: false, cases: [], detail: null
};
const labels = {
    queued: "Export queued", open: "Open", in_review: "In review", approved: "Approved", exported: "Exported",
    submitted: "Submitted", withdrawn: "Withdrawn", missing: "Missing", accepted: "Accepted", rejected: "Rejected"
};
const istOffset = 5.5 * 60 * 60 * 1000;
const dateFormat = new Intl.DateTimeFormat("en-IN", {
    timeZone: "Asia/Kolkata", day: "numeric", month: "short", year: "numeric",
    hour: "numeric", minute: "2-digit"
});
function element(tag, className, text) {
    const node = document.createElement(tag);
    if (className)
        node.className = className;
    if (text !== undefined && text !== null)
        node.textContent = String(text);
    return node;
}
function stamp(value) {
    if (!value)
        return null;
    const dated = /Z$|[+-]\d\d:\d\d$/.test(value) ? value : value + "+05:30";
    const time = new Date(dated);
    return Number.isFinite(time.valueOf()) ? time : null;
}
function formatted(value) {
    const date = stamp(value);
    return date ? dateFormat.format(date) + " IST" : "Unconfirmed";
}
function datetimeInput(value) {
    const date = stamp(value);
    return date ? new Date(date.getTime() + istOffset).toISOString().slice(0, 16) : "";
}
function deadlineFlag(item) {
    const due = stamp(item.due);
    if (!due || item.status === "submitted")
        return "";
    const difference = due.getTime() - Date.now();
    if (difference < 0)
        return "overdue";
    return difference < 48 * 60 * 60 * 1000 ? "due-soon" : "";
}
function feedback(message = "", isError = false) {
    const box = $("#feedback");
    box.textContent = message;
    box.classList.toggle("error", isError);
    box.hidden = !message;
}
async function api(path, body) {
    const init = { headers: { Accept: "application/json" } };
    if (body !== undefined) {
        init.method = "POST";
        init.headers["X-CSRFToken"] = viewState.csrf;
        if (body instanceof FormData) {
            init.body = body;
        }
        else {
            init.headers["Content-Type"] = "application/json";
            init.body = JSON.stringify(body);
        }
    }
    const response = await fetch(path, init);
    const data = await response.json().catch(() => ({}));
    if (typeof data.csrf === "string")
        viewState.csrf = data.csrf;
    if (!response.ok)
        throw new Error(data.error || `Request failed (${response.status}).`);
    return data;
}
function chip(status, caption) {
    return element("span", "chip " + status, caption || labels[status] || status);
}
function button(text, style, run) {
    const action = element("button", style, text);
    action.type = "button";
    action.addEventListener("click", async () => {
        action.disabled = true;
        try {
            await run();
        }
        catch (error) {
            feedback(error.message, true);
        }
        finally {
            action.disabled = false;
        }
    });
    return action;
}
function internalLink(url, text, className) {
    if (typeof url !== "string" || !url.startsWith("/") || url.startsWith("//") || url.includes("\\")) {
        return element("span", "", text);
    }
    const link = element("a", className, text);
    link.href = url;
    link.rel = "noreferrer";
    return link;
}
function modal(title, fields, submitLabel, submit) {
    $("#modal-title").textContent = title;
    const form = element("form", "stack");
    const detail = $("#modal-content");
    for (const config of fields) {
        const label = element("label", "", config.label);
        let input = element(config.type === "textarea" ? "textarea" : "input");
        if (input instanceof HTMLInputElement)
            input.type = config.type || "text";
        input.name = config.name;
        input.value = config.value || "";
        input.required = Boolean(config.required);
        if (config.accept && input instanceof HTMLInputElement)
            input.accept = config.accept;
        if (config.maxLength)
            input.maxLength = config.maxLength;
        label.append(input);
        form.append(label);
    }
    const errorBox = element("p", "modal-error");
    errorBox.hidden = true;
    errorBox.setAttribute("role", "alert");
    const save = element("button", "primary", submitLabel);
    save.type = "submit";
    form.append(errorBox, save);
    form.addEventListener("submit", async (event) => {
        event.preventDefault();
        save.disabled = true;
        errorBox.hidden = true;
        try {
            await submit(new FormData(form));
            $("#modal").close();
        }
        catch (error) {
            errorBox.textContent = error.message;
            errorBox.hidden = false;
        }
        finally {
            save.disabled = false;
        }
    });
    detail.replaceChildren(form);
    $("#modal").showModal();
}
async function session() {
    const data = await api("/api/session");
    viewState.user = data.user;
    viewState.ai = Boolean(data.ai);
    $("#loading").hidden = true;
    $("#login").hidden = Boolean(viewState.user);
    $("#signin-card").hidden = location.pathname === "/sign-up";
    $("#signup-card").hidden = location.pathname !== "/sign-up";
    $("#workspace").hidden = !viewState.user;
    $("#rail-user").hidden = !viewState.user;
    if (!viewState.user) {
        viewState.detail = null;
        viewState.cases = [];
        return;
    }
    if (location.pathname !== "/app")
        history.replaceState(null, "", "/app" + location.hash);
    $("#identity-name").textContent = viewState.user.username;
    $("#identity-role").textContent = viewState.user.workspace + " · " + viewState.user.role;
    $("#avatar").textContent = viewState.user.username.slice(0, 1).toUpperCase();
    $("#new-case").hidden = viewState.user.role !== "coordinator";
    $("#invite-team").hidden = viewState.user.role !== "coordinator";
    await route();
}
function renderMetrics() {
    const active = viewState.cases.filter((item) => item.status !== "submitted");
    const stats = [
        ["Active cases", active.length],
        ["Due in 48 hours", active.filter((item) => deadlineFlag(item) === "due-soon").length],
        ["Overdue", active.filter((item) => deadlineFlag(item) === "overdue").length],
        ["In review", active.filter((item) => item.status === "in_review").length]
    ];
    $("#metrics").replaceChildren(...stats.map(([label, count]) => {
        const card = element("div", "metric");
        card.append(element("span", "", label), element("strong", "", count));
        return card;
    }));
}
function renderList() {
    const phrase = $("#search").value.trim().toLocaleLowerCase();
    const status = $("#status-filter").value;
    const found = viewState.cases.filter((item) => (!status || status === item.status) &&
        (!phrase || [item.reference, item.title, item.installation, item.owner].some((value) => String(value || "").toLocaleLowerCase().includes(phrase))));
    if (!found.length) {
        $("#case-table").replaceChildren(element("p", "empty", viewState.cases.length ? "No complaints match these filters." : "No complaints yet."));
        return;
    }
    const wrap = element("div", "table-scroll");
    wrap.tabIndex = 0;
    wrap.setAttribute("role", "region");
    wrap.setAttribute("aria-label", "Complaint results");
    const table = element("table");
    const headingRow = table.createTHead().insertRow();
    for (const title of ["Complaint", "Installation", "Status", "Reply deadline", "Owner"]) {
        const th = element("th", "", title);
        th.scope = "col";
        headingRow.append(th);
    }
    const body = table.createTBody();
    for (const item of found) {
        const row = body.insertRow();
        const label = row.insertCell();
        const link = element("a", "", item.title);
        link.href = `#case/${item.id}`;
        label.append(link, element("small", "", item.reference));
        row.insertCell().textContent = item.installation;
        row.insertCell().append(chip(item.status));
        const due = row.insertCell();
        const flag = deadlineFlag(item);
        due.append(element("span", "", formatted(item.due)));
        if (flag)
            due.append(document.createElement("br"), chip(flag, flag === "overdue" ? "Overdue" : "Due soon"));
        row.insertCell().textContent = item.owner || "Unassigned";
    }
    wrap.append(table);
    $("#case-table").replaceChildren(wrap);
}
async function refreshDetail(id) {
    const detail = await api(`/api/cases/${id}`);
    if (location.hash !== `#case/${id}`)
        return;
    viewState.detail = detail;
    $("#case-list").hidden = true;
    $("#case-detail").hidden = false;
    $("#crumb-case").hidden = false;
    $("#crumb-case").textContent = detail.reference;
    renderDetail(detail);
}
async function route() {
    if (!viewState.user)
        return;
    feedback();
    const match = location.hash.match(/^#case\/(\d+)$/);
    if (match) {
        await refreshDetail(match[1]);
    }
    else {
        viewState.detail = null;
        $("#case-detail").hidden = true;
        $("#crumb-case").hidden = true;
        $("#case-list").hidden = false;
        viewState.cases = (await api("/api/cases")).cases;
        renderMetrics();
        renderList();
    }
}
async function act(item, action, changes = {}) {
    await api(`/api/cases/${item.id}/action`, { action, revision: item.revision, ...changes });
    await refreshDetail(item.id);
    feedback("Complaint updated.");
}
function objectFields(formData) {
    return Object.fromEntries(formData.entries());
}
function formAction(item, action, title, fields, submitLabel) {
    return button(title, "", () => modal(title, fields, submitLabel, (form) => act(item, action, objectFields(form))));
}
function noteFields(caseRecord, required = true) {
    return [
        { label: "Notice or complaint details", name: "notice", type: "textarea", value: caseRecord.notice, required, maxLength: 2500 },
        { label: "Reply deadline (IST)", name: "due", type: "datetime-local", value: datetimeInput(caseRecord.due) }
    ];
}
function renderItem(record, item) {
    const wrapper = element("article", "item");
    const heading = element("div", "item-header");
    heading.append(element("h3", "", item.label), chip(item.status, item.status === "submitted" ? "Proof submitted" : null));
    wrapper.append(heading);
    if (item.reason)
        wrapper.append(element("p", "", item.reason));
    if (item.evidence) {
        wrapper.append(internalLink(item.evidence.url, item.evidence.name || "Open evidence"));
    }
    const actions = element("div", "actions");
    if (viewState.user.role === "technician" && record.status === "open" && ["missing", "rejected", "submitted"].includes(item.status)) {
        actions.append(button(item.evidence ? "Replace evidence" : "Upload evidence", "", () => modal("Upload evidence", [{ label: "Photo (JPEG or PNG)", name: "file", type: "file", accept: "image/jpeg,image/png", required: true }], "Upload", async (form) => {
            form.set("revision", record.revision);
            form.set("item_id", item.id);
            await api(`/api/cases/${record.id}/upload`, form);
            await refreshDetail(record.id);
            feedback("Evidence uploaded.");
        })));
    }
    if (viewState.user.role === "coordinator" && record.status === "open" && item.status !== "withdrawn") {
        actions.append(button("Withdraw requirement", "ghost", () => modal("Withdraw requirement", [
            { label: "Reason for withdrawal", name: "reason", type: "textarea", required: true, maxLength: 240 }
        ], "Withdraw requirement", (form) => act(record, "withdraw", {
            item_id: item.id, reason: form.get("reason")
        }))));
    }
    if (viewState.user.role === "reviewer" && record.status === "in_review" && item.status === "submitted") {
        actions.append(button("Accept evidence", "", () => act(record, "item", { item_id: item.id, status: "accepted" })), button("Reject evidence", "", () => modal("Reject evidence", [
            { label: "Reason", name: "reason", type: "textarea", required: true, maxLength: 240 }
        ], "Reject evidence", (form) => act(record, "item", {
            item_id: item.id, status: "rejected", reason: form.get("reason")
        }))));
    }
    if (actions.childNodes.length)
        wrapper.append(actions);
    return wrapper;
}
function renderDetail(record) {
    const root = $("#case-detail");
    root.replaceChildren();
    const pageHead = element("div", "page-head");
    const intro = element("div");
    intro.append(element("h1", "", record.title), element("p", "", `${record.reference} · ${record.installation}`));
    pageHead.append(intro, chip(record.status));
    const layout = element("div", "detail-grid");
    const left = element("div", "stack");
    const right = element("aside", "stack");
    layout.append(left, right);
    root.append(pageHead, layout);
    const notice = element("section", "card");
    const noticeTitle = element("div", "card-title");
    noticeTitle.append(element("h2", "", "Complaint notice"));
    if (viewState.user.role === "coordinator")
        noticeTitle.append(formAction(record, "notice", "Revise notice", noteFields(record), "Save notice"));
    notice.append(noticeTitle, element("p", "notice", record.notice || "No notice recorded."));
    left.append(notice);
    const collection = element("section", "card");
    const collectionTitle = element("div", "card-title");
    collectionTitle.append(element("h2", "", "Evidence checklist"));
    if (viewState.user.role === "coordinator" && record.status === "open")
        collectionTitle.append(formAction(record, "add_item", "Add item", [
            { label: "Required evidence", name: "label", required: true, maxLength: 140 }
        ], "Add requirement"));
    collection.append(collectionTitle);
    for (const item of record.items || [])
        collection.append(renderItem(record, item));
    if (!record.items?.length)
        collection.append(element("p", "", "No evidence requirements recorded."));
    left.append(collection);
    const visits = element("section", "card");
    const visitTitle = element("div", "card-title");
    visitTitle.append(element("h2", "", "Service visits"));
    if (record.status === "open" && ["coordinator", "technician"].includes(viewState.user.role))
        visitTitle.append(formAction(record, "visit", "Record visit", [
            { label: "Work completed and follow-up", name: "notes", type: "textarea", required: true, maxLength: 1500 }
        ], "Save visit"));
    visits.append(visitTitle);
    if (record.visits?.length) {
        const timeline = element("ul", "timeline");
        for (const visit of record.visits) {
            const line = element("li", "", visit.notes);
            line.append(element("small", "", formatted(visit.at)));
            timeline.append(line);
        }
        visits.append(timeline);
    }
    else {
        visits.append(element("p", "", "No visits recorded."));
    }
    left.append(visits);
    const side = element("section", "card side");
    side.append(element("h2", "", "Case details"));
    const properties = element("dl");
    for (const [key, value] of [
        ["Reply deadline", formatted(record.due)],
        ["Owner", record.owner || "Unassigned"],
        ["Revision", record.revision],
        ...(record.receipt ? [["Submission reference", record.receipt]] : [])
    ]) {
        const entry = element("div");
        entry.append(element("dt", "", key), element("dd", "", value));
        properties.append(entry);
    }
    side.append(properties);
    right.append(side);
    const response = element("section", "card stack");
    response.append(element("h2", "", "Response"));
    const actions = element("div", "actions");
    if (record.status === "queued")
        actions.append(button("Check packet", "", () => refreshDetail(record.id)));
    if (viewState.user.role === "coordinator") {
        if (record.status === "open")
            actions.append(button("Send for review", "primary", () => act(record, "review")));
        if (record.status === "approved")
            actions.append(button("Export PDF", "primary", () => act(record, "export")));
        if (record.status === "exported")
            actions.append(formAction(record, "submit", "Record submission", [
                { label: "Submission receipt or reference", name: "receipt", required: true, maxLength: 140 }
            ], "Save submission"));
        const makeDraft = async (mode) => {
            const result = await api(`/api/cases/${record.id}/draft`, { mode });
            const draftLabel = mode === "ai" ? "AI-assisted draft · review required" : "Prepared draft · review required";
            draftBox.replaceChildren(element("h3", "", draftLabel), element("p", "draft", result.draft));
            draftBox.hidden = false;
            draftBox.focus();
        };
        actions.append(button("Prepare draft", "", () => makeDraft("local")));
        if (viewState.ai)
            actions.append(button("Prepare with local AI", "", () => makeDraft("ai")));
    }
    if (viewState.user.role === "reviewer" && record.status === "in_review") {
        actions.append(button("Approve response", "primary", () => act(record, "approve")), button("Return to coordinator", "", () => modal("Return to coordinator", [], "Return case", () => act(record, "return"))));
    }
    if (record.packet && viewState.user.role !== "technician")
        actions.append(internalLink(record.packet, "Download current PDF", "button"));
    if (actions.childNodes.length)
        response.append(actions);
    const draftBox = element("div");
    draftBox.hidden = true;
    draftBox.tabIndex = -1;
    response.append(draftBox);
    if (record.packets?.length && viewState.user.role !== "technician") {
        const history = element("ul", "timeline");
        for (const packet of record.packets) {
            const row = element("li");
            row.append(internalLink(packet.url, `Packet · revision ${packet.revision}`));
            if (packet.receipt)
                row.append(element("small", "", `Submission reference: ${packet.receipt}`));
            history.append(row);
        }
        response.append(history);
    }
    if (!actions.childNodes.length && (!record.packets?.length || viewState.user.role === "technician")) {
        response.append(element("p", "", "The response will appear here once it is ready."));
    }
    right.append(response);
    const log = element("section", "card");
    log.append(element("h2", "", "Activity"));
    const timeline = element("ol", "timeline");
    for (const event of record.events || []) {
        const item = element("li", "", event.label);
        item.append(element("small", "", formatted(event.at)));
        timeline.append(item);
    }
    log.append(timeline.childNodes.length ? timeline : element("p", "", "No case activity."));
    right.append(log);
}
$("#login-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    feedback();
    const form = event.currentTarget;
    const submit = form.querySelector("button");
    submit.disabled = true;
    try {
        await api("/api/login", objectFields(new FormData(form)));
        form.reset();
        await session();
    }
    catch (error) {
        feedback(error.message, true);
    }
    finally {
        submit.disabled = false;
    }
});
$("#account-type").addEventListener("change", () => {
    const joining = $("#account-type").value === "join";
    for (const [id, active] of [["#workspace-field", !joining], ["#invite-field", joining]]) {
        const label = $(id);
        const input = label.querySelector("input");
        label.hidden = !active;
        input.disabled = !active;
        input.required = active;
    }
});
$("#signup-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    feedback();
    const form = event.currentTarget;
    const submit = form.querySelector("button");
    submit.disabled = true;
    try {
        await api("/api/signup", objectFields(new FormData(form)));
        form.reset();
        await session();
    }
    catch (error) {
        feedback(error.message, true);
    }
    finally {
        submit.disabled = false;
    }
});
$("#invite-team").addEventListener("click", () => {
    $("#modal-title").textContent = "Invite a teammate";
    const panel = element("div", "stack");
    const description = element("p", "", "Create a one-time code for a technician or reviewer. It expires in 24 hours.");
    const result = element("input", "team-code");
    result.readOnly = true;
    result.hidden = true;
    result.setAttribute("aria-label", "Team invite code");
    for (const role of ["technician", "reviewer"]) {
        panel.append(button("Invite " + role, "", async () => {
            const invite = await api("/api/invites", { role });
            result.value = invite.code;
            result.hidden = false;
            result.focus();
            result.select();
        }));
    }
    panel.prepend(description);
    panel.append(result);
    $("#modal-content").replaceChildren(panel);
    $("#modal").showModal();
});
$("#logout-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    const submit = event.currentTarget.querySelector("button");
    submit.disabled = true;
    try {
        await api("/api/logout", {});
        feedback();
        $("#case-detail").replaceChildren();
        $("#case-table").replaceChildren();
        location.assign("/sign-in");
    }
    catch (error) {
        feedback(error.message, true);
    }
    finally {
        submit.disabled = false;
    }
});
$("#new-case").addEventListener("click", () => modal("New complaint", [
    { label: "Complaint title", name: "title", required: true, maxLength: 160 },
    { label: "Installation reference", name: "installation", required: true, maxLength: 160 },
    ...noteFields({}, false)
], "Create complaint", async (form) => {
    const result = await api("/api/cases", objectFields(form));
    if (result.id || result.case?.id)
        location.hash = `case/${result.id || result.case.id}`;
    else
        await route();
}));
$("#close-modal").addEventListener("click", () => $("#modal").close());
$("#search").addEventListener("input", renderList);
$("#status-filter").addEventListener("change", renderList);
window.addEventListener("hashchange", () => route().catch((error) => feedback(error.message, true)));
session().catch((error) => {
    $("#loading").hidden = true;
    feedback(error.message, true);
});
