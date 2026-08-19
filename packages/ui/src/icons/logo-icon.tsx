import { SVGProps } from "react";

const LogoIcon = ({
  stroke = "#fff",
  ...props
}: { stroke?: string } & SVGProps<SVGSVGElement>) => {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      width="1em"
      height="1em"
      viewBox="0 0 547 712"
      {...props}
    >
      <path
        d="M1240.32,530.14q0,185-59,268t-214.5,83q-155.51,0-214.5-85t-59-267.5q0-182.49,60-271t213-88.5q153,0,213.5,88T1240.32,530.14Zm-468-2q0,152,40,218.5t154.5,66.5q114.5,0,154-65t39.5-218q0-153-41-223t-153.5-70q-112.5,0-153,69.5T772.32,528.14Z"
        transform="translate(-693.32 -169.14)"
      />
      <rect x="427.45" y="194.12" width="115.53" height="102.86" />
      <rect x="8.99" y="471.43" width="115.53" height="102.86" />
      <circle cx="285.74" cy="408.78" r="66.86" />
      <rect x="265.07" y="256.03" width="42.27" height="308.74" />
      <polygon points="377.5 304.25 193.99 308.06 282.44 147.23 377.5 304.25" />
    </svg>
  );
};

export default LogoIcon;
