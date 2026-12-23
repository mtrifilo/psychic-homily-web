import { defineRailway, github, project, service } from "railway/iac";

// A named partial owns only the resources declared here. Keep this export:
// a file without it owns the whole project, and applying that in an environment
// where no partial was applied before deletes every resource it does not
// declare, both databases included.
export const partial = "backend";

// The same backend runs under a different service name in each environment, and
// each environment deploys from its own branch.
const BACKENDS: Record<string, { name: string; branch: string }> = {
  stage: { name: "passionate-art", branch: "main" },
  production: { name: "psychic-homily-web", branch: "production" },
};

export default defineRailway((ctx) => {
  const target = BACKENDS[ctx.environment];
  if (!target) {
    throw new Error(`No backend service is declared for environment "${ctx.environment}"`);
  }

  const backend = service(target.name, {
    source: github("mtrifilo/psychic-homily-web", {
      branch: target.branch,
      checkSuites: false,
      rootDirectory: "/backend",
    }),
    // Relative to rootDirectory.
    build: { builder: "DOCKERFILE", dockerfilePath: "Dockerfile" },

    // LIVENESS ONLY: do NOT point this at /health/ready.
    //
    // This gates a NEW deployment going live: if it never returns 200 the
    // deploy is marked failed and the previous deployment keeps serving.
    // Railway does not poll it once a deployment is live, so it is not a
    // runtime monitor.
    //
    // /health returns 200 whenever the process is serving, even with the
    // database down, and that is deliberate. The server already exits at boot
    // when it cannot reach the database, so a deployment with a broken
    // dependency never reaches this check.
    //
    // /health/ready is the 503-on-dependency-failure endpoint, for external
    // uptime monitoring: it pages a human and gates no deploy.
    // See backend/internal/api/handlers/system/health.go.
    healthcheck: "/health",
    healthcheckTimeout: 120,
    deploy: { restartPolicyType: "ON_FAILURE", restartPolicyMaxRetries: 3 },
  });

  return project("psychic-homily", {
    // Variables stay in Railway: this file never reads or writes them.
    variables: { managed: false },
    resources: [backend],
  });
});
