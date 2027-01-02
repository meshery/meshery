export const resolveSelectedOrganization = (organizations, userPrefs) => {
  const orgList = Array.isArray(organizations) ? organizations : [];
  // `selectedOrganizationId` is the canonical key (schemas v1beta1
  // user.Preference, and what meshery-cloud reads and writes). Meshery Server
  // used to spell it `selectedOrganizationID`; the legacy read below keeps
  // preferences persisted under that spelling resolving until they are
  // rewritten on the next selection.
  const selectedOrganizationId =
    userPrefs?.selectedOrganizationId ?? userPrefs?.selectedOrganizationID;
  const existingSelectedOrganization = orgList.find((org) => org.id === selectedOrganizationId);

  return {
    selectedOrganization: existingSelectedOrganization ?? orgList[0],
    didFallback: !existingSelectedOrganization,
  };
};
