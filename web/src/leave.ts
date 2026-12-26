/** Opens a page of another server. A module of its own, because tests have no other servers. */
export const leave = (url: string) => window.location.assign(url);
