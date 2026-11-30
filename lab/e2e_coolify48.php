<?php
// Test-lab only: Coolify 4.8 features that the API cannot create.
//   ACTION=volume WEB_UUID=...  mount the existing Docker volume e2e-external
//                               (is_external) at /ext of the web application
//   ACTION=seed   SVC_UUID=...  two template revisions ("revert") of a service
//   ACTION=verify SVC_UUID=... WEB_UUID=...  both arrived as they were
chdir('/var/www/html');
require '/var/www/html/vendor/autoload.php';
$app = require '/var/www/html/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Models\Application;
use App\Models\LocalPersistentVolume;
use App\Models\Service;

$revisions = [
    ['docker_compose_raw' => "services:\n  sleeper:\n    image: busybox:1.36\n    command: sleep 1\n", 'template_reference_hash' => 'e2e-rev-1'],
    ['docker_compose_raw' => "services:\n  sleeper:\n    image: busybox:1.36\n    command: sleep 2\n", 'template_reference_hash' => 'e2e-rev-2'],
];

switch (getenv('ACTION')) {
    case 'volume':
        $web = Application::where('uuid', getenv('WEB_UUID'))->firstOrFail();
        LocalPersistentVolume::create([
            'name' => 'e2e-external', 'mount_path' => '/ext', 'host_path' => null,
            'resource_id' => $web->id, 'resource_type' => $web->getMorphClass(),
            'is_external' => true, 'is_preview_suffix_enabled' => false,
        ]);
        break;
    case 'seed':
        $service = Service::where('uuid', getenv('SVC_UUID'))->firstOrFail();
        foreach ($revisions as $r) {
            $service->templateRevisions()->create($r);
        }
        break;
    case 'verify':
        $service = Service::where('uuid', getenv('SVC_UUID'))->firstOrFail();
        $got = $service->templateRevisions()->reorder('id')->get()
            ->map(fn ($r) => ['docker_compose_raw' => $r->docker_compose_raw, 'template_reference_hash' => $r->template_reference_hash])->all();
        if ($got !== $revisions) {
            throw new RuntimeException('service template revisions not preserved: '.json_encode(array_column($got, 'template_reference_hash')));
        }
        echo "ok  service template revisions (revert history) preserved with their service\n";
        $web = Application::where('uuid', getenv('WEB_UUID'))->firstOrFail();
        $volume = $web->persistentStorages()->where('mount_path', '/ext')->firstOrFail();
        if (! $volume->is_external || $volume->name !== 'e2e-external') {
            throw new RuntimeException("existing volume became {$volume->name} (external: ".var_export($volume->is_external, true).')');
        }
        echo "ok  existing (external) volume kept its name and setting\n";
        break;
    default:
        fwrite(STDERR, "ACTION must be volume, seed or verify\n");
        exit(2);
}
