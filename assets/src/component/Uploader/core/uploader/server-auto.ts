import { UnknownPolicyError } from "../errors";
import Base from "./base";

// No transfer may use the policy-list placeholder. Base.run creates exactly
// one session and hands its real policy to the existing driver implementation.
export default class ServerAuto extends Base {
  public upload = async (): Promise<never> => {
    throw new UnknownPolicyError("Server did not select a concrete upload policy.", this.task.policy);
  };
}
