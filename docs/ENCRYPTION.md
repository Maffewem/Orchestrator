# Encrypted disks and volumes (Beta)

Devices > a device > Disks.

- **A data disk or partition:** Format > *Encrypt this disk*. This erases it.
- **A volume on the system disk (SD card, eMMC):** Encrypted volumes > *New volume*. This reserves a container file of the chosen size and erases nothing. 2 GB is always left free. The operating system is not encrypted.

Put workers' folders inside the mount point, for example `/mnt/private/photos:/data`. The folder shows an *Encrypted* label on the worker. Docker named volumes are not encrypted.

Needs `cryptsetup` on the device (`sudo apt install cryptsetup`) and an agent running directly on the device, not in a container.

*Erase* destroys an encrypted volume or wipes an encrypted disk so it can be used again.

## Keys and unlocking

The server creates a random key per disk, stores it sealed with its secret key, and sends it to that one device when the agent reports the disk as locked. A recovery key is shown once when the disk is set up; `sudo cryptsetup open /dev/sdX1 name` accepts it without the server.

While locked, the empty mount point is marked immutable, so a worker fails to start instead of writing unencrypted data. After unlocking, the agent restarts the workers that use the disk. A disk locked from the dashboard stays locked until unlocked there.

The key travels in the agent's connection to the server: turn on *Require HTTPS for agents* on an untrusted network.

## What it protects

A disk, card or device taken away from the server's reach, or a disk that is thrown away. It does not protect a running, unlocked device. Someone who takes the server's database **and** its secret key has the disk keys.

CPUs with AES instructions use AES-XTS; others (Raspberry Pi 4 and older) use Adiantum, falling back to AES if the kernel lacks it.

## Moving, failover, replicas

A worker with data on an encrypted disk only goes to a device with an unlocked encrypted disk or volume at the same path. If there is none, it is not moved. Stacks (Compose) are not checked. A server standby holds the keys in its database copy and unlocks disks once promoted.

Volume backups leave the device unencrypted; set a backup password to encrypt them on the server.
