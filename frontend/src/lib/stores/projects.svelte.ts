/**
 * Reactive Svelte 5 store managing Reqora's multi-project workspaces,
 * archive/delete lifecycle mutations, project member rosters, and Owner-only
 * platform Developer role administration.
 */
import { ApiError, apiFetch } from '$lib/api/client';
import { authStore } from '$lib/stores/auth.svelte';
import type {
	CreateProjectRequest,
	PlatformUser,
	Project,
	ProjectMember,
	UpdateProjectRequest,
	UpdateUserRoleRequest,
	UpdateUserRoleResponse,
	UserRole
} from '$lib/types/domain';

/** Sorts projects with active projects first, then most recently updated first. */
function sortProjects(list: Project[]): Project[] {
	return [...list].sort((a, b) => {
		const aArchived = a.archived_at !== null;
		const bArchived = b.archived_at !== null;
		if (aArchived !== bArchived) {
			return aArchived ? 1 : -1;
		}
		return b.updated_at.localeCompare(a.updated_at);
	});
}

/** Internal reactive projects & RBAC management state container. */
class ProjectsStore {
	/** All projects visible to the authenticated user (active & archived). */
	projects = $state<Project[]>([]);
	/** True while the sidebar project list is being fetched. */
	loading = $state<boolean>(false);
	/** True once the project list has been successfully hydrated at least once. */
	loaded = $state<boolean>(false);
	/** Safe non-technical error message if project loading failed. */
	error = $state<string | null>(null);

	private inflightLoad: Promise<Project[]> | null = null;
	private loadSeq = 0;

	/**
	 * Fetches `GET /api/projects` and updates the reactive project switcher list.
	 * Deduplicates concurrent calls unless `force` is true, and uses a monotonic
	 * sequence guard so stale responses can never overwrite a newer forced refresh.
	 *
	 * @param options - Optional force flag and custom fetch implementation for tests.
	 * @returns Ordered list of authorized {@link Project} items.
	 */
	async loadProjects(options?: { force?: boolean; fetchImpl?: typeof fetch }): Promise<Project[]> {
		const force = options?.force ?? false;
		if (!force && this.inflightLoad) {
			return this.inflightLoad;
		}
		if (!force && this.loaded) {
			return this.projects;
		}

		const seq = ++this.loadSeq;
		this.loading = true;
		this.error = null;

		const run = (async (): Promise<Project[]> => {
			try {
				const res = await apiFetch<{ projects: Project[] }>('/api/projects', {
					method: 'GET',
					fetchImpl: options?.fetchImpl
				});
				if (seq !== this.loadSeq) {
					return this.projects;
				}
				this.projects = sortProjects(res.projects);
				this.loaded = true;
				this.error = null;
				return this.projects;
			} catch (err) {
				if (seq === this.loadSeq) {
					this.error =
						err instanceof ApiError
							? err.message
							: 'Unable to load projects right now. Please try again.';
				}
				throw err;
			} finally {
				if (seq === this.loadSeq) {
					this.loading = false;
					this.inflightLoad = null;
				}
			}
		})();

		this.inflightLoad = run;
		return run;
	}

	/**
	 * Fetches a single project via `GET /api/projects/{projectId}` and syncs it
	 * into the local cache.
	 *
	 * @param projectId - Target project UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Resolved {@link Project}.
	 */
	async fetchProject(projectId: string, options?: { fetchImpl?: typeof fetch }): Promise<Project> {
		const res = await apiFetch<{ project: Project }>(
			`/api/projects/${encodeURIComponent(projectId)}`,
			{
				method: 'GET',
				fetchImpl: options?.fetchImpl
			}
		);
		this.upsertProject(res.project);
		return res.project;
	}

	/**
	 * Creates a new project via `POST /api/projects` (Owner-only) and prepends
	 * it into the reactive project list.
	 *
	 * @param payload - Project name and optional description.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Newly created {@link Project}.
	 */
	async createProject(
		payload: CreateProjectRequest,
		options?: { fetchImpl?: typeof fetch }
	): Promise<Project> {
		const res = await apiFetch<{ project: Project }>('/api/projects', {
			method: 'POST',
			json: payload,
			csrfToken: authStore.csrfToken,
			fetchImpl: options?.fetchImpl
		});
		this.upsertProject(res.project);
		this.loaded = true;
		return res.project;
	}

	/**
	 * Updates an active project's name and/or description via
	 * `PATCH /api/projects/{projectId}` (Owner-only).
	 *
	 * @param projectId - Target project UUID.
	 * @param payload - Partial project fields to update.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Updated {@link Project}.
	 */
	async updateProject(
		projectId: string,
		payload: UpdateProjectRequest,
		options?: { fetchImpl?: typeof fetch }
	): Promise<Project> {
		const res = await apiFetch<{ project: Project }>(
			`/api/projects/${encodeURIComponent(projectId)}`,
			{
				method: 'PATCH',
				json: payload,
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		this.upsertProject(res.project);
		return res.project;
	}

	/**
	 * Archives an active project into read-only mode via
	 * `POST /api/projects/{projectId}/archive` (Owner-only).
	 *
	 * @param projectId - Target project UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Archived {@link Project}.
	 */
	async archiveProject(
		projectId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<Project> {
		const res = await apiFetch<{ project: Project }>(
			`/api/projects/${encodeURIComponent(projectId)}/archive`,
			{
				method: 'POST',
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		this.upsertProject(res.project);
		return res.project;
	}

	/**
	 * Restores an archived project back to active mode via
	 * `POST /api/projects/{projectId}/unarchive` (Owner-only).
	 *
	 * @param projectId - Target project UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Restored active {@link Project}.
	 */
	async unarchiveProject(
		projectId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<Project> {
		const res = await apiFetch<{ project: Project }>(
			`/api/projects/${encodeURIComponent(projectId)}/unarchive`,
			{
				method: 'POST',
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		this.upsertProject(res.project);
		return res.project;
	}

	/**
	 * Permanently deletes an already-archived project via
	 * `POST /api/projects/{projectId}/delete` after exact typed-name confirmation.
	 *
	 * @param projectId - Archived project UUID.
	 * @param confirmName - Exact project name typed by the Owner.
	 * @param options - Optional custom fetch implementation for tests.
	 */
	async deleteArchivedProject(
		projectId: string,
		confirmName: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<void> {
		await apiFetch<void>(`/api/projects/${encodeURIComponent(projectId)}/delete`, {
			method: 'POST',
			json: { confirm_name: confirmName },
			csrfToken: authStore.csrfToken,
			fetchImpl: options?.fetchImpl
		});
		this.projects = this.projects.filter((p) => p.id !== projectId);
	}

	/**
	 * Fetches active members of a project via `GET /api/projects/{projectId}/members`
	 * (Owner and assigned Developers only).
	 *
	 * @param projectId - Target project UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Active {@link ProjectMember} roster.
	 */
	async fetchMembers(
		projectId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectMember[]> {
		const res = await apiFetch<{ members: ProjectMember[] }>(
			`/api/projects/${encodeURIComponent(projectId)}/members`,
			{
				method: 'GET',
				fetchImpl: options?.fetchImpl
			}
		);
		return res.members;
	}

	/**
	 * Assigns a global Developer to an active project via
	 * `POST /api/projects/{projectId}/members/developers` (Owner-only).
	 *
	 * @param projectId - Active project UUID.
	 * @param userId - Global developer user UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Newly created {@link ProjectMember}.
	 */
	async assignDeveloper(
		projectId: string,
		userId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<ProjectMember> {
		const res = await apiFetch<{ member: ProjectMember }>(
			`/api/projects/${encodeURIComponent(projectId)}/members/developers`,
			{
				method: 'POST',
				json: { user_id: userId },
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		this.adjustMemberCount(projectId, 1);
		return res.member;
	}

	/**
	 * Soft-removes an active non-owner member from an active project via
	 * `DELETE /api/projects/{projectId}/members/{userId}` (Owner-only).
	 *
	 * @param projectId - Active project UUID.
	 * @param userId - Target member user UUID.
	 * @param options - Optional custom fetch implementation for tests.
	 */
	async removeMember(
		projectId: string,
		userId: string,
		options?: { fetchImpl?: typeof fetch }
	): Promise<void> {
		await apiFetch<void>(
			`/api/projects/${encodeURIComponent(projectId)}/members/${encodeURIComponent(userId)}`,
			{
				method: 'DELETE',
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
		this.adjustMemberCount(projectId, -1);
	}

	/**
	 * Lists registered platform users via `GET /api/admin/users` (Owner-only)
	 * with optional role and search query filters.
	 *
	 * @param filters - Optional role and search substring filters.
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Matching {@link PlatformUser} list.
	 */
	async fetchPlatformUsers(
		filters?: { role?: UserRole | 'all'; q?: string },
		options?: { fetchImpl?: typeof fetch }
	): Promise<PlatformUser[]> {
		const params = new URLSearchParams();
		if (filters?.role && filters.role !== 'all') {
			params.set('role', filters.role);
		}
		if (filters?.q && filters.q.trim().length > 0) {
			params.set('q', filters.q.trim());
		}
		const suffix = params.size > 0 ? `?${params.toString()}` : '';
		const res = await apiFetch<{ users: PlatformUser[] }>(`/api/admin/users${suffix}`, {
			method: 'GET',
			fetchImpl: options?.fetchImpl
		});
		return res.users;
	}

	/**
	 * Promotes a Client to Developer or demotes a Developer to Client via
	 * `PATCH /api/admin/users/{userId}/role` (Owner-only).
	 *
	 * @param userId - Target platform user UUID.
	 * @param globalRole - Target role (`'developer'` or `'client'`).
	 * @param options - Optional custom fetch implementation for tests.
	 * @returns Updated user record and count of revoked developer project memberships.
	 */
	async updateUserGlobalRole(
		userId: string,
		globalRole: UpdateUserRoleRequest['global_role'],
		options?: { fetchImpl?: typeof fetch }
	): Promise<UpdateUserRoleResponse> {
		return apiFetch<UpdateUserRoleResponse>(
			`/api/admin/users/${encodeURIComponent(userId)}/role`,
			{
				method: 'PATCH',
				json: { global_role: globalRole },
				csrfToken: authStore.csrfToken,
				fetchImpl: options?.fetchImpl
			}
		);
	}

	/** Inserts or replaces a project inside the sorted reactive list. */
	private upsertProject(project: Project): void {
		const next = this.projects.filter((p) => p.id !== project.id);
		next.push(project);
		this.projects = sortProjects(next);
	}

	/** Optimistically updates a cached project's active member count. */
	private adjustMemberCount(projectId: string, delta: number): void {
		this.projects = this.projects.map((p) =>
			p.id === projectId ? { ...p, member_count: Math.max(1, p.member_count + delta) } : p
		);
	}

	/**
	 * Immediately removes a project from the local sidebar cache when the server
	 * pushes `project.access_revoked` over WebSocket after member removal or
	 * developer demotion.
	 *
	 * @param projectId - Revoked project UUID.
	 */
	removeProjectLocally(projectId: string): void {
		this.projects = this.projects.filter((p) => p.id !== projectId);
	}

	/** Clears cached projects on sign-out or between isolated unit tests. */
	resetForTests(): void {
		this.loadSeq++;
		this.projects = [];
		this.loading = false;
		this.loaded = false;
		this.error = null;
		this.inflightLoad = null;
	}
}

/** Singleton reactive projects & RBAC store for the Reqora SPA. */
export const projectsStore = new ProjectsStore();
